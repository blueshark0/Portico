package infrastructure

import (
	"context"
	"log"
	"time"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

// RequestLogWriter 在写入前按当时的价格计算并落库 total_cost / has_pricing / pricing_kind /
// pricing_key：费用随行冻结，统计与档位过滤直接读这几列。
type RequestLogWriter struct {
	pricing *modelpricing.Service
}

// NewRequestLogWriter 使用组合根构建的定价服务；与查询、成本维护共用同一份价格。
func NewRequestLogWriter(pricing *modelpricing.Service) *RequestLogWriter {
	return &RequestLogWriter{pricing: pricing}
}

const (
	requestLogWriteAttempts    = 3
	requestLogWriteBaseBackoff = 200 * time.Millisecond
)

func (w *RequestLogWriter) pricingService() *modelpricing.Service {
	if w == nil {
		return nil
	}
	return w.pricing
}

func (w *RequestLogWriter) Process(batch []*observabilitydomain.RequestLog) error {
	pricing := w.pricingService()
	logs := make([]*observabilitydomain.RequestLog, 0, len(batch))
	for _, logEntry := range batch {
		if logEntry != nil {
			decorateRequestLogCost(pricing, logEntry)
			logs = append(logs, logEntry)
		}
	}
	return insertRequestLogsWithRetry(logs, pricing != nil)
}

func (w *RequestLogWriter) ProcessSingle(item *observabilitydomain.RequestLog) error {
	if item == nil {
		return nil
	}
	pricing := w.pricingService()
	decorateRequestLogCost(pricing, item)
	err := insertRequestLogsWithRetry([]*observabilitydomain.RequestLog{item}, pricing != nil)
	if err != nil {
		log.Printf("写入 request_log 失败: %v\n", err)
	}
	return err
}

// costComputed 为 false 时（定价服务不可用）费用列写 NULL，留给启动维护回填。
func insertRequestLogsWithRetry(logs []*observabilitydomain.RequestLog, costComputed bool) error {
	if len(logs) == 0 {
		return nil
	}

	var err error
	for attempt := 1; attempt <= requestLogWriteAttempts; attempt++ {
		err = insertRequestLogs(logs, costComputed)
		if err == nil {
			return nil
		}
		if !isSQLiteBusyErr(err) {
			return err
		}
		if attempt < requestLogWriteAttempts {
			time.Sleep(time.Duration(attempt) * requestLogWriteBaseBackoff)
		}
	}

	log.Printf("写入 request_log 失败: 数据库持续繁忙，已丢弃 %d 条记录: %v\n", len(logs), err)
	return nil
}

func insertRequestLogs(logs []*observabilitydomain.RequestLog, costComputed bool) error {
	db, err := storage.DB(storage.RequestLogDBName)
	if err != nil {
		return err
	}

	requestLogWriteMu.Lock()
	defer requestLogWriteMu.Unlock()

	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	const insertSQL = `INSERT INTO request_log (
		platform,
		model,
		response_model,
		provider,
		provider_id,
		http_code,
		input_tokens,
		output_tokens,
		cache_create_tokens,
		cache_read_tokens,
		reasoning_tokens,
		is_stream,
		is_fast,
		duration_sec,
		ttft_sec,
		created_at,
		total_cost,
		has_pricing,
		pricing_kind,
		pricing_key,
		session_id
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	stmt, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, logEntry := range logs {
		if logEntry == nil {
			continue
		}
		if _, err := stmt.ExecContext(
			ctx,
			logEntry.Platform,
			logEntry.Model,
			logEntry.ResponseModel,
			logEntry.Provider,
			logEntry.ProviderID.String(),
			logEntry.HttpCode,
			logEntry.InputTokens,
			logEntry.OutputTokens,
			logEntry.CacheCreateTokens,
			logEntry.CacheReadTokens,
			logEntry.ReasoningTokens,
			boolToInt(logEntry.IsStream),
			boolToInt(logEntry.IsFast),
			logEntry.DurationSec,
			logEntry.TTFTSec,
			requestLogCreatedAt(logEntry.CreatedAt),
			costColumn(costComputed, logEntry.TotalCost),
			costColumn(costComputed, boolToInt(logEntry.HasPricing)),
			costColumn(costComputed, logEntry.PricingKind),
			costColumn(costComputed, logEntry.PricingKey),
			logEntry.SessionID,
		); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	markRequestLogDataChanged()
	return nil
}

// costColumn 在费用未计算时返回 nil（写入 NULL）。
func costColumn(computed bool, value any) any {
	if !computed {
		return nil
	}
	return value
}
