package infrastructure

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"portico/internal/shared/kernel"
)

// v1.0.0 的 request_log：只有名称列，以及按名称建的两个索引。
const v1RequestLogSchema = `
	CREATE TABLE request_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT, platform TEXT, model TEXT, response_model TEXT, provider TEXT,
		http_code INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_create_tokens INTEGER,
		cache_read_tokens INTEGER, reasoning_tokens INTEGER, is_stream INTEGER DEFAULT 0, is_fast INTEGER DEFAULT 0,
		duration_sec REAL DEFAULT 0, ttft_sec REAL DEFAULT 0, created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		total_cost REAL, has_pricing INTEGER, session_id TEXT);
	CREATE INDEX idx_request_log_provider_created_at ON request_log(provider, created_at DESC);
	CREATE INDEX idx_request_log_platform_provider_created_at ON request_log(platform, provider, created_at DESC);
`

func indexExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}

func TestRequestLogUpgradeReplacesNameIndexesWithProviderIDIndexes(t *testing.T) {
	db := openRequestLogTestDB(t, filepath.Join(t.TempDir(), "request_log.db"), 1, 1)
	if _, err := db.Exec(v1RequestLogSchema); err != nil {
		t.Fatal(err)
	}
	if err := EnsureRequestLogTableWithDB(db); err != nil {
		t.Fatalf("EnsureRequestLogTableWithDB: %v", err)
	}
	for _, name := range []string{"idx_request_log_provider_created_at", "idx_request_log_platform_provider_created_at"} {
		if indexExists(t, db, name) {
			t.Fatalf("name index %s must be dropped", name)
		}
	}
	for _, name := range []string{"idx_request_log_provider_id_created_at", "idx_request_log_platform_provider_id_created_at"} {
		if !indexExists(t, db, name) {
			t.Fatalf("id index %s missing", name)
		}
	}
}

// 旧行按 (平台, 名称快照) 换算标识，与 app.db、session.db 的迁移得到同一结果；
// 名称为空的行写入空串离开队列。回填可以中断，下次启动从剩余行继续。
func TestBackfillRequestLogProviderIDs(t *testing.T) {
	db := openRequestLogTestDB(t, filepath.Join(t.TempDir(), "request_log.db"), 1, 1)
	if _, err := db.Exec(v1RequestLogSchema); err != nil {
		t.Fatal(err)
	}
	seed := []struct{ platform, name string }{
		{"claude", "Alpha"}, {"claude", "Alpha"}, {"codex", "Alpha"}, {"claude", ""},
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < requestLogProviderBatchSize+10; i++ { // 跨批次
		row := seed[i%len(seed)]
		if _, err := tx.Exec(`INSERT INTO request_log(platform, provider, created_at) VALUES (?, ?, ?)`,
			row.platform, row.name, time.Now().UTC().Format(timeLayout)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO request_log(platform, provider) VALUES ('gemini', NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := EnsureRequestLogTableWithDB(db); err != nil {
		t.Fatalf("EnsureRequestLogTableWithDB: %v", err)
	}
	if err := ensureRequestLogProviderPendingIndex(db); err != nil {
		t.Fatal(err)
	}

	// 模拟只完成了第一批就退出。
	firstBatch, err := readRequestLogProviderBatch(db, 0)
	if err != nil || len(firstBatch) != requestLogProviderBatchSize {
		t.Fatalf("first batch = %d err=%v", len(firstBatch), err)
	}
	if err := writeRequestLogProviderBatch(db, firstBatch); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := db.QueryRow(`SELECT COUNT(*) FROM request_log WHERE provider_id IS NULL`).Scan(&pending); err != nil || pending != 11 {
		t.Fatalf("pending after first batch = %d err=%v", pending, err)
	}

	if err := backfillRequestLogProviderIDs(db); err != nil {
		t.Fatalf("resume backfill: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM request_log WHERE provider_id IS NULL`).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("pending after resume = %d err=%v", pending, err)
	}

	want := map[[2]string]string{
		{"claude", "Alpha"}: kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha").String(),
		{"codex", "Alpha"}:  kernel.LegacyProviderID(kernel.PlatformCodex, "Alpha").String(),
		{"claude", ""}:      "",
		{"gemini", ""}:      "",
	}
	rows, err := db.Query(`SELECT DISTINCT platform, COALESCE(provider, ''), provider_id FROM request_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var platform, name, providerID string
		if err := rows.Scan(&platform, &name, &providerID); err != nil {
			t.Fatal(err)
		}
		if expected, ok := want[[2]string{platform, name}]; !ok || expected != providerID {
			t.Fatalf("%s/%q -> %q, want %q", platform, name, providerID, expected)
		}
		seen++
	}
	if seen != len(want) {
		t.Fatalf("expected %d distinct (platform, name, id) rows, got %d", len(want), seen)
	}
}

// 按标识分组：同一供应商改名前后的日志合并成一项，同名的不同供应商分成两项。
func TestProviderDailyStatsGroupsByProviderID(t *testing.T) {
	// ProviderDailyStats 统计的是真实时钟下的"今天"，日志就写在当前时刻。
	db := setupRangeQueryTestDB(t)
	now := time.Now()
	alphaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha")
	for _, row := range []struct {
		id   any // nil 表示尚未回填标识的旧行
		name string
	}{
		{"p-renamed", "old name"}, {"p-renamed", "new name"}, {"p-a", "same"}, {"p-b", "same"},
		{nil, "Alpha"}, {nil, "Alpha"}, {alphaID.String(), "Alpha"}, {nil, "Beta"},
	} {
		if _, err := db.Exec(`INSERT INTO request_log(platform, provider, provider_id, model, http_code, input_tokens, output_tokens,
			cache_create_tokens, cache_read_tokens, reasoning_tokens, is_fast, created_at)
			VALUES ('claude', ?, ?, 'gpt-4.1', 200, 1, 1, 0, 0, 0, 0, ?)`,
			row.name, row.id, now.UTC().Format(timeLayout)); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := newSQLiteQueriesOn("request_log").ProviderDailyStats("claude")
	if err != nil {
		t.Fatalf("ProviderDailyStats: %v", err)
	}
	requests := map[kernel.ProviderID]int64{}
	for _, stat := range stats {
		requests[stat.ProviderID] = stat.TotalRequests
	}
	// 回填前的旧行按回填后的标识归组：Alpha 的两条旧行与一条已回填的行合为一项，Beta 单独一项。
	betaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Beta")
	if len(stats) != 5 || requests["p-renamed"] != 2 || requests["p-a"] != 1 || requests["p-b"] != 1 ||
		requests[alphaID] != 3 || requests[betaID] != 1 {
		t.Fatalf("unexpected grouping: %+v", stats)
	}
}
