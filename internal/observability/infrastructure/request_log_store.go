package infrastructure

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

const RequestLogRetentionDays = 30

const requestLogCheckpointThreshold = 1000

var requestLogWriteMu sync.Mutex

// 日志写入、删除或回填后递增版本，使相应的统计缓存失效。
var requestLogDataVersion atomic.Uint64

func currentRequestLogDataVersion() uint64 {
	return requestLogDataVersion.Load()
}

func markRequestLogDataChanged() {
	requestLogDataVersion.Add(1)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func requestLogCreatedAt(createdAt string) string {
	if strings.TrimSpace(createdAt) != "" {
		return createdAt
	}
	return time.Now().UTC().Format(timeLayout)
}

func CleanupOldRequestLogs(retentionDays int) error {
	if retentionDays <= 0 {
		return nil
	}
	db, err := storage.DB(storage.RequestLogDBName)
	if err != nil {
		return err
	}

	requestLogWriteMu.Lock()
	defer requestLogWriteMu.Unlock()

	cutoff := fmt.Sprintf("-%d day", retentionDays)
	res, err := db.Exec("DELETE FROM request_log WHERE created_at < datetime('now', ?)", cutoff)
	if err != nil {
		if isNoSuchTableErr(err) {
			return nil
		}
		return err
	}
	if rows, err := res.RowsAffected(); err == nil && rows > 0 {
		markRequestLogDataChanged()
		log.Printf("清理 %d 条过期 request_log 记录\n", rows)
		if rows >= requestLogCheckpointThreshold {
			if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				log.Printf("执行 wal_checkpoint 失败: %v\n", err)
			}
		}
	}
	if _, err := db.Exec("PRAGMA optimize"); err != nil {
		log.Printf("执行 PRAGMA optimize 失败: %v\n", err)
	}
	return nil
}

func isNoSuchTableErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "no such table")
}

func isSQLiteBusyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "sqlite_locked")
}

func EnsureRequestLogTableWithDB(db *sql.DB) error {
	const createTableSQL = `CREATE TABLE IF NOT EXISTS request_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		platform TEXT,
		model TEXT,
		response_model TEXT,
		provider TEXT,
		provider_id TEXT,
		http_code INTEGER,
		input_tokens INTEGER,
		output_tokens INTEGER,
		cache_create_tokens INTEGER,
		cache_read_tokens INTEGER,
		reasoning_tokens INTEGER,
		is_stream INTEGER DEFAULT 0,
		is_fast INTEGER DEFAULT 0,
		duration_sec REAL DEFAULT 0,
		ttft_sec REAL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		total_cost REAL,
		has_pricing INTEGER,
		pricing_kind TEXT,
		pricing_key TEXT,
		session_id TEXT
	)`

	if _, err := db.Exec(createTableSQL); err != nil {
		return err
	}

	// 费用列不能设默认值。NULL 表示尚未计算，包括定价服务不可用时写入的记录。
	// 已计价的旧行可能缺少计价来源，界面会省略该信息。
	if err := storage.EnsureColumns(db, "request_log", []storage.ColumnDef{
		{Name: "created_at", Definition: "DATETIME"},
		{Name: "response_model", Definition: "TEXT"},
		{Name: "is_stream", Definition: "INTEGER DEFAULT 0"},
		{Name: "is_fast", Definition: "INTEGER DEFAULT 0"},
		{Name: "duration_sec", Definition: "REAL DEFAULT 0"},
		{Name: "ttft_sec", Definition: "REAL DEFAULT 0"},
		{Name: "total_cost", Definition: "REAL"},
		{Name: "has_pricing", Definition: "INTEGER"},
		{Name: "pricing_kind", Definition: "TEXT"},
		{Name: "pricing_key", Definition: "TEXT"},
		{Name: "session_id", Definition: "TEXT"},
		// 旧记录用 NULL 表示标识待回填，缺少名称无法换算时写入空串。
		{Name: "provider_id", Definition: "TEXT"},
	}); err != nil {
		return err
	}
	if _, err := db.Exec("UPDATE request_log SET created_at = CURRENT_TIMESTAMP WHERE created_at IS NULL OR created_at = ''"); err != nil {
		return err
	}

	indexStatements := []string{
		"CREATE INDEX IF NOT EXISTS idx_request_log_platform_created_at ON request_log(platform, created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_request_log_provider_id_created_at ON request_log(provider_id, created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_request_log_platform_provider_id_created_at ON request_log(platform, provider_id, created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_request_log_created_at ON request_log(created_at)",
		"CREATE INDEX IF NOT EXISTS idx_request_log_platform_session ON request_log(platform, session_id)",
		// 按供应商标识筛选后，名称快照不再需要单独建索引。
		"DROP INDEX IF EXISTS idx_request_log_provider_created_at",
		"DROP INDEX IF EXISTS idx_request_log_platform_provider_created_at",
	}
	for _, stmt := range indexStatements {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

// 已回填的行会离开部分索引，后续启动只需查找剩余行。
func ensureRequestLogUnpricedIndex(db *sql.DB) error {
	requestLogWriteMu.Lock()
	defer requestLogWriteMu.Unlock()
	_, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_request_log_unpriced ON request_log(id) WHERE total_cost IS NULL")
	return err
}

// RunRequestLogCostMaintenance 首次建索引和回填耗时随历史数据量增长，须在后台执行。
// 只补算尚无费用的记录，已写入的金额保持不变。
func RunRequestLogCostMaintenance(pricing *modelpricing.Service) error {
	db, err := storage.DB(storage.RequestLogDBName)
	if err != nil {
		return err
	}
	if err := ensureRequestLogUnpricedIndex(db); err != nil {
		return err
	}
	return backfillRequestLogCosts(db, pricing)
}

// 按当前价格分批回填。每批提交后统计缓存失效，中断后只需处理剩余记录。
func backfillRequestLogCosts(db *sql.DB, pricing *modelpricing.Service) error {
	if pricing == nil {
		// 保留 NULL 等下次启动重试，回填前无法按费用档位筛选这些记录。
		return nil
	}
	var afterID int64
	total := 0
	for {
		updates, err := readRequestLogCostBatch(db, pricing, afterID)
		if err != nil {
			return err
		}
		if len(updates) == 0 {
			break
		}
		if err := writeRequestLogCostBatch(db, updates); err != nil {
			return err
		}
		afterID = updates[len(updates)-1].id
		total += len(updates)
	}
	if total > 0 {
		log.Printf("已为 %d 条历史 request_log 记录回填费用列\n", total)
	}
	return nil
}

const requestLogCostBatchSize = 500

type requestLogCostUpdate struct {
	id         int64
	totalCost  float64
	hasPricing bool
	kind       string
	key        string
}

func readRequestLogCostBatch(db *sql.DB, pricing *modelpricing.Service, afterID int64) ([]requestLogCostUpdate, error) {
	rows, err := db.Query(`SELECT id, model, input_tokens, output_tokens, cache_create_tokens, cache_read_tokens, is_fast
		FROM request_log WHERE total_cost IS NULL AND id > ? ORDER BY id LIMIT ?`, afterID, requestLogCostBatchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	updates := make([]requestLogCostUpdate, 0, requestLogCostBatchSize)
	for rows.Next() {
		var id int64
		var model sql.NullString
		var input, output, cacheCreate, cacheRead, isFast sql.NullInt64
		if err := rows.Scan(&id, &model, &input, &output, &cacheCreate, &cacheRead, &isFast); err != nil {
			return nil, err
		}
		cost := pricing.CalculateCost(model.String, modelpricing.UsageSnapshot{
			InputTokens:       int(input.Int64),
			OutputTokens:      int(output.Int64),
			CacheCreateTokens: int(cacheCreate.Int64),
			CacheReadTokens:   int(cacheRead.Int64),
			IsFast:            isFast.Int64 != 0,
		})
		updates = append(updates, requestLogCostUpdate{
			id:         id,
			totalCost:  cost.TotalCost,
			hasPricing: cost.HasPricing,
			kind:       string(cost.MatchKind),
			key:        cost.MatchedKey,
		})
	}
	return updates, rows.Err()
}

func writeRequestLogCostBatch(db *sql.DB, updates []requestLogCostUpdate) error {
	requestLogWriteMu.Lock()
	defer requestLogWriteMu.Unlock()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("UPDATE request_log SET total_cost = ?, has_pricing = ?, pricing_kind = ?, pricing_key = ? WHERE id = ? AND total_cost IS NULL")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, update := range updates {
		if _, err := stmt.Exec(update.totalCost, boolToInt(update.hasPricing), update.kind, update.key, update.id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	markRequestLogDataChanged()
	return nil
}
