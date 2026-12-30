package infrastructure

import (
	"context"
	"database/sql"
	"strings"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/kernel"
)

const requestLogSelectColumns = `
	id,
	COALESCE(platform, ''),
	COALESCE(model, ''),
	COALESCE(response_model, ''),
	COALESCE(provider, ''),
	COALESCE(provider_id, ''),
	COALESCE(session_id, ''),
	COALESCE(http_code, 0),
	COALESCE(input_tokens, 0),
	COALESCE(output_tokens, 0),
	COALESCE(cache_create_tokens, 0),
	COALESCE(cache_read_tokens, 0),
	COALESCE(reasoning_tokens, 0),
	COALESCE(created_at, ''),
	COALESCE(is_stream, 0),
	COALESCE(is_fast, 0),
	COALESCE(duration_sec, 0),
	COALESCE(ttft_sec, 0),
	COALESCE(total_cost, 0),
	COALESCE(has_pricing, 0),
	COALESCE(pricing_kind, ''),
	COALESCE(pricing_key, '')`

func (q *SQLiteQueries) ListRequestLogs(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string, page int, pageSize int) (observabilitydomain.RequestLogPage, error) {
	page, pageSize = normalizeRequestLogPagination(page, pageSize)
	result := observabilitydomain.RequestLogPage{
		Items:    []observabilitydomain.RequestLog{},
		Page:     page,
		PageSize: pageSize,
	}
	db, err := q.readDB()
	if err != nil {
		return result, err
	}
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	where, args := requestLogListWhere(platform, providerID, rangeKey, costTier, httpStatus)
	if err := tx.QueryRow("SELECT COUNT(*) FROM request_log"+where, args...).Scan(&result.Total); err != nil {
		if isNoSuchTableErr(err) {
			result.Total = 0
			return result, nil
		}
		return result, err
	}
	if result.Total == 0 {
		return result, tx.Commit()
	}

	args = append(args, pageSize, (page-1)*pageSize)
	items, err := q.queryRequestLogs(tx, requestLogPageSQL(where), args...)
	if err != nil {
		if isNoSuchTableErr(err) {
			result.Total = 0
			return result, nil
		}
		return result, err
	}
	result.Items = items
	return result, tx.Commit()
}

// 按请求入队时间倒序，SQLite 可沿时间索引取满一页后停止，避免对整个范围排序。
// 入队时间只精确到秒，同秒再按 ID 倒序，保证分页顺序稳定。
func requestLogPageIDsSQL(where string) string {
	return "SELECT id FROM request_log" + where + " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"
}

// 先确定当前页的 ID，再读取完整记录，避免读取被跳过记录的全部字段。
func requestLogPageSQL(where string) string {
	return "WITH page_ids AS MATERIALIZED (" + requestLogPageIDsSQL(where) + ") SELECT " + requestLogSelectColumns +
		" FROM request_log WHERE id IN (SELECT id FROM page_ids) ORDER BY created_at DESC, id DESC"
}

func requestLogListWhere(platform string, providerID kernel.ProviderID, rangeKey, costTier, httpStatus string) (string, []any) {
	rangeSpec := buildLogRangeSpec(rangeKey, timeNow())
	where := " WHERE created_at >= ? AND created_at < ?"
	args := []any{rangeSpec.startUTCString(), rangeSpec.endUTCString()}
	where, args = appendRequestLogFilters(where, args, platform, providerID, normalizeRequestLogCostTier(costTier))
	statusClause, statusArgs := httpStatusSQLClause(normalizeRequestLogHTTPStatus(httpStatus))
	where += statusClause
	args = append(args, statusArgs...)
	return where, args
}

func appendRequestLogFilters(where string, args []any, platform string, providerID kernel.ProviderID, normalizedCostTier string) (string, []any) {
	if platform != "" {
		where += " AND platform = ?"
		args = append(args, platform)
	}
	if !providerID.IsZero() {
		where += " AND provider_id = ?"
		args = append(args, providerID.String())
	}
	costClause, costArgs := costTierSQLClause(normalizedCostTier)
	where += costClause
	args = append(args, costArgs...)
	return where, args
}

type requestLogQuerier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func (q *SQLiteQueries) queryRequestLogs(db requestLogQuerier, query string, args ...any) ([]observabilitydomain.RequestLog, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]observabilitydomain.RequestLog, 0)
	for rows.Next() {
		var logEntry observabilitydomain.RequestLog
		if err := rows.Scan(
			&logEntry.ID,
			&logEntry.Platform,
			&logEntry.Model,
			&logEntry.ResponseModel,
			&logEntry.Provider,
			&logEntry.ProviderID,
			&logEntry.SessionID,
			&logEntry.HttpCode,
			&logEntry.InputTokens,
			&logEntry.OutputTokens,
			&logEntry.CacheCreateTokens,
			&logEntry.CacheReadTokens,
			&logEntry.ReasoningTokens,
			&logEntry.CreatedAt,
			&logEntry.IsStream,
			&logEntry.IsFast,
			&logEntry.DurationSec,
			&logEntry.TTFTSec,
			&logEntry.TotalCost,
			&logEntry.HasPricing,
			&logEntry.PricingKind,
			&logEntry.PricingKey,
		); err != nil {
			return nil, err
		}
		logEntry.CostTier = classifyRequestLogCostTier(logEntry.HasPricing, logEntry.TotalCost)
		logs = append(logs, logEntry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return logs, nil
}

// 递归 CTE 每次沿索引跳到下一个供应商标识，避免遍历所有日志逐条去重。
func requestLogProvidersSQL(platform string) (string, []any) {
	filter := ""
	var args []any
	if platform != "" {
		filter = " AND platform = ?"
		args = []any{platform, platform}
	}
	return "WITH RECURSIVE providers(provider_id) AS (" +
		"SELECT MIN(provider_id) FROM request_log WHERE provider_id > ''" + filter +
		" UNION ALL SELECT (SELECT MIN(provider_id) FROM request_log WHERE provider_id > providers.provider_id" + filter + ")" +
		" FROM providers WHERE providers.provider_id IS NOT NULL)" +
		" SELECT provider_id FROM providers WHERE provider_id IS NOT NULL", args
}

const requestLogLatestProviderSnapshotSQL = `SELECT COALESCE(platform, ''), COALESCE(provider, '')
	FROM request_log WHERE provider_id = ? ORDER BY created_at DESC LIMIT 1`

// ListProviders 取每个供应商最近的名称快照，由 facade 补上当前名称或标记已删除。
func (q *SQLiteQueries) ListProviders(platform string) ([]observabilitydomain.LogProviderOption, error) {
	db, err := q.readDB()
	if err != nil {
		return nil, err
	}
	query, args := requestLogProvidersSQL(platform)
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	ids := make([]kernel.ProviderID, 0)
	for rows.Next() {
		var id kernel.ProviderID
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	options := make([]observabilitydomain.LogProviderOption, 0, len(ids))
	for _, id := range ids {
		option := observabilitydomain.LogProviderOption{ProviderID: id}
		if err := db.QueryRow(requestLogLatestProviderSnapshotSQL, id.String()).Scan(&option.Platform, &option.Name); err != nil {
			return nil, err
		}
		option.Name = strings.TrimSpace(option.Name)
		options = append(options, option)
	}
	return options, nil
}
