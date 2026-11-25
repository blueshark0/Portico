package infrastructure

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

func TestSQLiteRepositoryOnlyListsMainSessions(t *testing.T) {
	repo, cleanup := newSessionRepositoryForTest(t)
	defer cleanup()

	for _, sessionID := range []string{"main", "background", "promoted"} {
		if err := repo.BindSessionToProvider("codex", sessionID, "provider-a"); err != nil {
			t.Fatalf("bind %s: %v", sessionID, err)
		}
	}
	for _, sessionID := range []string{"background", "promoted"} {
		if err := repo.RecordSessionBackground("codex", sessionID, true); err != nil {
			t.Fatalf("hide %s: %v", sessionID, err)
		}
	}
	// 记忆提取可以复用主会话 ID，后台请求不能覆盖主会话的可见状态。
	if err := repo.RecordSessionBackground("codex", "main", false); err != nil {
		t.Fatalf("mark main session: %v", err)
	}
	if err := repo.RecordSessionBackground("codex", "main", true); err != nil {
		t.Fatalf("record background traffic on main session: %v", err)
	}

	sessions, err := repo.GetPlatformSessions("codex")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].SessionID != "main" {
		t.Fatalf("expected only the main session, got %+v", sessions)
	}
	provider, err := repo.GetSessionProvider("codex", "background")
	if err != nil || provider != "provider-a" {
		t.Fatalf("hidden sessions must retain routing state: provider=%q err=%v", provider, err)
	}

	// 同一 ID 后续出现主会话请求时，恢复展示。
	if err := repo.RecordSessionBackground("codex", "promoted", false); err != nil {
		t.Fatalf("promote session: %v", err)
	}
	sessions, err = repo.GetPlatformSessions("codex")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("expected main and promoted sessions, got %+v", sessions)
	}

	if err := repo.BindSessionToProvider("claude", "claude-main", "provider-a"); err != nil {
		t.Fatalf("bind Claude session: %v", err)
	}
	claudeSessions, err := repo.GetPlatformSessions("claude")
	if err != nil || len(claudeSessions) != 1 {
		t.Fatalf("other platforms must remain visible without Codex classification: sessions=%+v err=%v", claudeSessions, err)
	}
}

func openRawSessionDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dbName := "sessions_test_" + t.Name()
	if err := storage.OpenConnection(storage.ConnectionConfig{
		Name: dbName, Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "session.db"),
	}); err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { _ = storage.CloseConnection(dbName) })
	db, err := storage.DB(dbName)
	if err != nil {
		t.Fatal(err)
	}
	return db, dbName
}

func sqliteObjectExists(t *testing.T, db *sql.DB, kind, name string) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND name = ?`, kind, name).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}

func columnExists(t *testing.T, db *sql.DB, column string) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('session_provider_binding') WHERE name = ?`, column).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}

// 旧绑定按 (平台, 名称) 换算成与 app.db 迁移相同的标识，时间与可见性原样保留。
func TestSQLiteRepositorySchemaUpgradeConvertsLegacyBindings(t *testing.T) {
	recent := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	cases := []struct {
		name   string
		schema string
		seed   string
	}{
		{
			name: "table before hidden column",
			schema: `CREATE TABLE session_provider_binding (
				id INTEGER PRIMARY KEY AUTOINCREMENT, platform TEXT NOT NULL, session_id TEXT NOT NULL,
				provider_name TEXT NOT NULL, last_success_at DATETIME NOT NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP, UNIQUE(platform, session_id))`,
			seed: `INSERT INTO session_provider_binding (platform, session_id, provider_name, last_success_at) VALUES
				('claude', 'main', 'Alpha', ?), ('codex', 'x', 'Alpha', ?), ('claude', 'empty', '', ?)`,
		},
		{
			name: "v1.0.0 table",
			schema: `CREATE TABLE session_provider_binding (
				id INTEGER PRIMARY KEY AUTOINCREMENT, platform TEXT NOT NULL, session_id TEXT NOT NULL,
				provider_name TEXT NOT NULL, last_success_at DATETIME NOT NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP, hidden INTEGER NOT NULL DEFAULT 0,
				UNIQUE(platform, session_id));
				CREATE INDEX idx_session_provider_lookup ON session_provider_binding(platform, provider_name, last_success_at DESC)`,
			seed: `INSERT INTO session_provider_binding (platform, session_id, provider_name, last_success_at, hidden) VALUES
				('claude', 'main', 'Alpha', ?, 0), ('codex', 'x', 'Alpha', ?, 0), ('claude', 'empty', '', ?, 0),
				('claude', 'bg', 'Alpha', ` + "datetime('now')" + `, 1)`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, dbName := openRawSessionDB(t)
			if _, err := db.Exec(tc.schema); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(tc.seed, recent, recent, recent); err != nil {
				t.Fatal(err)
			}

			repo := NewSQLiteRepository(dbName)
			for run := 1; run <= 2; run++ { // 第二次启动必须是空操作
				if err := repo.EnsureSchema(); err != nil {
					t.Fatalf("EnsureSchema run %d: %v", run, err)
				}
				claudeAlpha := kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha")
				if got, err := repo.GetSessionProvider("claude", "main"); err != nil || got != claudeAlpha {
					t.Fatalf("run %d: claude/main = %q err=%v, want %q", run, got, err, claudeAlpha)
				}
				if got, err := repo.GetSessionProvider("codex", "x"); err != nil || got != kernel.LegacyProviderID(kernel.PlatformCodex, "Alpha") {
					t.Fatalf("run %d: codex/x = %q err=%v", run, got, err)
				}
				visible, err := repo.GetPlatformSessions("claude")
				if err != nil || len(visible) != 1 || visible[0].SessionID != "main" {
					t.Fatalf("run %d: 只有可见会话 main 应保留可见（空名称行丢弃、后台行保持隐藏）: %+v err=%v", run, visible, err)
				}
				if !visible[0].LastSuccessAt.Equal(recent) {
					t.Fatalf("run %d: last_success_at changed: %v != %v", run, visible[0].LastSuccessAt, recent)
				}
				all, err := repo.ListSessionsNotBoundTo("claude", nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, id := range all {
					if id == "empty" {
						t.Fatalf("run %d: row without provider name must be dropped: %v", run, all)
					}
				}
				if columnExists(t, db, "provider_name") || !columnExists(t, db, "provider_id") {
					t.Fatalf("run %d: provider_name must be replaced by provider_id", run)
				}
				if sqliteObjectExists(t, db, "index", "idx_session_provider_lookup") ||
					!sqliteObjectExists(t, db, "index", "idx_session_binding_provider") {
					t.Fatalf("run %d: name index must be replaced by the id index", run)
				}
			}
		})
	}
}

// 迁移失败时丢弃旧绑定、按新结构重建，而不是阻断启动：绑定只是一小时有效的粘滞提示。
func TestSQLiteRepositoryFailedMigrationStartsEmpty(t *testing.T) {
	db, dbName := openRawSessionDB(t)
	// last_success_at 为 NULL 的损坏数据无法拷进 NOT NULL 的新表。
	if _, err := db.Exec(`CREATE TABLE session_provider_binding (
			id INTEGER PRIMARY KEY AUTOINCREMENT, platform TEXT NOT NULL, session_id TEXT NOT NULL,
			provider_name TEXT NOT NULL, last_success_at DATETIME,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP, hidden INTEGER NOT NULL DEFAULT 0,
			UNIQUE(platform, session_id));
		INSERT INTO session_provider_binding (platform, session_id, provider_name, last_success_at) VALUES ('claude', 's', 'Alpha', NULL);`); err != nil {
		t.Fatal(err)
	}
	repo := NewSQLiteRepository(dbName)
	if err := repo.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema must recover from a failed migration: %v", err)
	}
	if columnExists(t, db, "provider_name") || !columnExists(t, db, "provider_id") {
		t.Fatal("table must be recreated with the new schema")
	}
	ids, err := repo.ListSessionsNotBoundTo("claude", nil)
	if err != nil || len(ids) != 0 {
		t.Fatalf("recreated table must be empty: %v err=%v", ids, err)
	}
	if err := repo.BindSessionToProvider("claude", "fresh", "p1"); err != nil {
		t.Fatalf("recreated table must accept bindings: %v", err)
	}
}

func TestSQLiteRepositoryListsSessionsByProvider(t *testing.T) {
	repo, _ := newSessionRepositoryForTest(t)
	for _, binding := range []struct {
		platform, session string
		provider          kernel.ProviderID
	}{
		{"claude", "a1", "pa"}, {"claude", "a2", "pa"}, {"claude", "b1", "pb"}, {"claude", "c1", "pc"}, {"codex", "a3", "pa"},
	} {
		if err := repo.BindSessionToProvider(binding.platform, binding.session, binding.provider); err != nil {
			t.Fatal(err)
		}
	}
	sorted := func(ids []string, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(ids)
		return strings.Join(ids, ",")
	}
	if got := sorted(repo.ListSessionsBoundTo("claude", []kernel.ProviderID{"pa", "pc"})); got != "a1,a2,c1" {
		t.Fatalf("bound to pa/pc = %s", got)
	}
	if got := sorted(repo.ListSessionsNotBoundTo("claude", []kernel.ProviderID{"pa", "pc"})); got != "b1" {
		t.Fatalf("not bound to pa/pc = %s", got)
	}
	if got := sorted(repo.ListSessionsNotBoundTo("claude", nil)); got != "a1,a2,b1,c1" {
		t.Fatalf("no live providers must list every claude session, got %s", got)
	}
	if got := sorted(repo.ListSessionsBoundTo("claude", nil)); got != "" {
		t.Fatalf("empty provider set must match nothing, got %s", got)
	}
}

func newSessionRepositoryForTest(t *testing.T) (*SQLiteRepository, func()) {
	t.Helper()
	dbName := "sessions_test_" + t.Name()
	dbPath := filepath.Join(t.TempDir(), "session.db")
	if err := storage.OpenConnection(storage.ConnectionConfig{
		Name: dbName, Driver: "sqlite", DSN: dbPath,
	}); err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() { _ = storage.CloseConnection(dbName) })
	repo := NewSQLiteRepository(dbName)
	if err := repo.EnsureSchema(); err != nil {
		t.Fatal(err)
	}
	return repo, func() { _ = storage.CloseConnection(dbName) }
}

func TestSQLiteRepositoryCleansSessionsAfterOneHourForAllPlatforms(t *testing.T) {
	repo, cleanup := newSessionRepositoryForTest(t)
	defer cleanup()
	db, err := storage.DB("sessions_test_" + t.Name())
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	for _, platform := range kernel.AllPlatforms() {
		for _, row := range []struct {
			suffix string
			last   time.Time
		}{
			{suffix: "active", last: now.Add(-30 * time.Minute)},
			{suffix: "expired", last: now.Add(-2 * time.Hour)},
		} {
			sessionID := platform.String() + "-" + row.suffix
			if _, err := db.Exec(`INSERT INTO session_provider_binding
				(platform, session_id, provider_id, last_success_at, created_at, hidden)
				VALUES (?, ?, 'provider-a', ?, ?, 0)`, platform.String(), sessionID, row.last, row.last); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := repo.CleanExpiredSessions(); err != nil {
		t.Fatalf("clean expired sessions: %v", err)
	}
	for _, platform := range kernel.AllPlatforms() {
		activeID := platform.String() + "-active"
		provider, err := repo.GetSessionProvider(platform.String(), activeID)
		if err != nil || provider != "provider-a" {
			t.Fatalf("%s active binding: provider=%q err=%v", platform, provider, err)
		}
		var expiredCount int
		if err := db.QueryRow(`SELECT COUNT(*) FROM session_provider_binding
			WHERE platform = ? AND session_id = ?`, platform.String(), platform.String()+"-expired").Scan(&expiredCount); err != nil {
			t.Fatal(err)
		}
		if expiredCount != 0 {
			t.Fatalf("%s expired binding was not cleaned", platform)
		}
	}
}

func TestGetRecentPlatformSessionsAppliesVisibilityExpiryAndLimit(t *testing.T) {
	const name = "recent_sessions_test"
	if err := storage.OpenConnection(storage.ConnectionConfig{Name: name, Driver: "sqlite", DSN: storage.SQLiteDSN(filepath.Join(t.TempDir(), "session.db")), MaxOpenConn: 1, MaxIdleConn: 1}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.CloseConnection(name) })
	repo := NewSQLiteRepository(name)
	if err := repo.EnsureSchema(); err != nil {
		t.Fatal(err)
	}
	db, err := storage.DB(name)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	timeout := kernel.PlatformClaude.SessionTimeout()
	for _, row := range []struct {
		platform, id string
		last         time.Time
		hidden       int
	}{
		{"claude", "old", now.Add(-time.Minute * 3), 0},
		{"claude", "mid", now.Add(-time.Minute * 2), 0},
		{"claude", "new", now.Add(-time.Minute), 0},
		{"claude", "hidden", now, 1},
		{"claude", "expired", now.Add(-timeout - time.Minute), 0},
		{"codex", "other", now, 0},
	} {
		if _, err := db.Exec(`INSERT INTO session_provider_binding (platform, session_id, provider_id, last_success_at, created_at, hidden) VALUES (?, ?, 'p', ?, ?, ?)`,
			row.platform, row.id, row.last, row.last, row.hidden); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.GetRecentPlatformSessions("claude", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].SessionID != "new" || got[1].SessionID != "mid" {
		t.Fatalf("unexpected recent sessions: %+v", got)
	}
	all, err := repo.GetRecentPlatformSessions("claude", 10)
	if err != nil || len(all) != 3 {
		t.Fatalf("expected visible unexpired sessions only: %+v, %v", all, err)
	}

	var id, parent, unused int
	var detail string
	if err := db.QueryRow(`EXPLAIN QUERY PLAN SELECT platform FROM session_provider_binding
		WHERE platform = ? AND hidden = 0 AND last_success_at >= ?
		ORDER BY last_success_at DESC, session_id ASC LIMIT ?`, "claude", now, 5).Scan(&id, &parent, &unused, &detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "idx_session_cleanup") {
		t.Fatalf("expected the recent query to use idx_session_cleanup: %s", detail)
	}
}
