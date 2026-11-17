package infrastructure

import (
	"path/filepath"
	"testing"
	"time"

	"portico/internal/shared/storage"
)

func TestRequestLogQueriesReturnResponseModel(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*60*60)
	now := time.Date(2026, time.March, 16, 12, 0, 0, 0, loc)
	dbPath := filepath.Join(t.TempDir(), "request_log.db")
	db := openRequestLogTestDB(t, dbPath, 0, 0)
	if err := EnsureRequestLogTableWithDB(db); err != nil {
		t.Fatalf("EnsureRequestLogTableWithDB: %v", err)
	}
	setRangeTestClock(t, now)

	_, err := db.Exec(`
		INSERT INTO request_log (platform, model, response_model, provider, session_id, http_code, created_at)
		VALUES
			('claude', 'claude-sonnet-4-5', 'claude-3-5-haiku-20241022', 'alpha', 's-1', 200, ?),
			('claude', 'claude-opus-4-1', NULL, 'alpha', 's-2', 200, ?)`,
		now.Add(-time.Minute).UTC().Format(timeLayout),
		now.Add(-2*time.Minute).UTC().Format(timeLayout),
	)
	if err != nil {
		t.Fatalf("seed response models: %v", err)
	}

	queries := newSQLiteQueriesOn(storage.RequestLogDBName)
	page, err := queries.ListRequestLogs("", "", "today", "all", "all", 1, 15)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("ListRequestLogs: items=%+v err=%v", page.Items, err)
	}
	if got := page.Items[0].ResponseModel; got != "claude-3-5-haiku-20241022" {
		t.Fatalf("list response model = %q", got)
	}
	if got := page.Items[1].ResponseModel; got != "" {
		t.Fatalf("historical NULL must scan as empty string, got %q", got)
	}

	exported, err := queries.ExportRequestLogs("", "", "today", "all", "all")
	if err != nil || len(exported) != 2 || exported[0].ResponseModel != "claude-3-5-haiku-20241022" {
		t.Fatalf("ExportRequestLogs: items=%+v err=%v", exported, err)
	}
	sessionLogs, err := queries.ListSessionRequestLogs("claude", "s-1")
	if err != nil || len(sessionLogs) != 1 || sessionLogs[0].ResponseModel != "claude-3-5-haiku-20241022" {
		t.Fatalf("ListSessionRequestLogs: items=%+v err=%v", sessionLogs, err)
	}
}
