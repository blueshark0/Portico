package bootstrap

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	observabilityinfra "portico/internal/observability/infrastructure"
	routinginfra "portico/internal/routing/infrastructure"
	sessionsinfra "portico/internal/sessions/infrastructure"
	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"

	_ "modernc.org/sqlite"
)

// seedV1DataDir 按 v1.0.0 的形态预置三个库：整数供应商 ID、按名称的会话绑定与请求日志。
func seedV1DataDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exec := func(file, script string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(script); err != nil {
			t.Fatalf("seed %s: %v", file, err)
		}
	}
	exec("app.db", `
		CREATE TABLE route_profiles (platform TEXT PRIMARY KEY, default_provider_id INTEGER NULL, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE providers (
			platform TEXT NOT NULL, id INTEGER NOT NULL, name TEXT NOT NULL, api_url TEXT NOT NULL DEFAULT '', api_key TEXT NOT NULL DEFAULT '',
			official_site TEXT NOT NULL DEFAULT '', tint TEXT NOT NULL DEFAULT '', accent TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 0,
			position INTEGER NOT NULL, supported_models_json TEXT NOT NULL DEFAULT '{}', model_mapping_json TEXT NOT NULL DEFAULT '{}',
			model_mapping_schemes_json TEXT NOT NULL DEFAULT '[]', active_model_mapping_scheme TEXT NOT NULL DEFAULT '',
			request_body_replacements_json TEXT NOT NULL DEFAULT '[]', proxy_mode TEXT NOT NULL DEFAULT '', proxy_url TEXT NOT NULL DEFAULT '',
			insecure_skip_verify INTEGER NOT NULL DEFAULT 0, archived INTEGER NOT NULL DEFAULT 0, archived_at DATETIME NULL,
			PRIMARY KEY(platform, id), UNIQUE(platform, name));
		CREATE TABLE schema_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO schema_meta(key, value) VALUES ('routing.legacy_imported', '1');
		INSERT INTO providers(platform, id, name, api_url, api_key, position) VALUES
			('claude', 1, 'Alpha', 'https://alpha.example', 'sk-alpha', 1),
			('claude', 2, 'Beta', 'https://beta.example', 'sk-beta', 2);
		INSERT INTO route_profiles(platform, default_provider_id) VALUES ('claude', 2);
	`)
	exec("session.db", `
		CREATE TABLE session_provider_binding (
			id INTEGER PRIMARY KEY AUTOINCREMENT, platform TEXT NOT NULL, session_id TEXT NOT NULL, provider_name TEXT NOT NULL,
			last_success_at DATETIME NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP, hidden INTEGER NOT NULL DEFAULT 0,
			UNIQUE(platform, session_id));
		INSERT INTO session_provider_binding(platform, session_id, provider_name, last_success_at) VALUES
			('claude', 'bound-to-alpha', 'Alpha', datetime('now')),
			('claude', 'bound-to-deleted', 'Ghost', datetime('now'));
	`)
	exec("request_log.db", `
		CREATE TABLE request_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT, platform TEXT, model TEXT, response_model TEXT, provider TEXT, http_code INTEGER,
			input_tokens INTEGER, output_tokens INTEGER, cache_create_tokens INTEGER, cache_read_tokens INTEGER, reasoning_tokens INTEGER,
			is_stream INTEGER DEFAULT 0, is_fast INTEGER DEFAULT 0, duration_sec REAL DEFAULT 0, ttft_sec REAL DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP, total_cost REAL, has_pricing INTEGER, session_id TEXT);
		CREATE INDEX idx_request_log_provider_created_at ON request_log(provider, created_at DESC);
		INSERT INTO request_log(platform, model, provider, http_code, created_at) VALUES
			('claude', 'claude-sonnet-4', 'Alpha', 200, datetime('now')),
			('claude', 'claude-sonnet-4', 'Ghost', 200, datetime('now'));
	`)
}

func backupCount(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, routinginfra.ProviderIdentityBackupDirName))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// 从 v1.0.0 升级：三个库各自独立换算，得到同一套稳定标识；再次启动不重复迁移。
func TestInitializeUpgradesV1DataToStableProviderIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	dataDir, err := storage.AppDataDir()
	if err != nil {
		t.Fatal(err)
	}
	seedV1DataDir(t, dataDir)

	alphaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha")
	betaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Beta")
	ghostID := kernel.LegacyProviderID(kernel.PlatformClaude, "Ghost")

	for run := 1; run <= 2; run++ {
		if err := NewInitializer().Initialize(); err != nil {
			t.Fatalf("Initialize run %d: %v", run, err)
		}

		profile, err := routinginfra.NewSQLiteStore().GetProfile(context.Background(), kernel.PlatformClaude)
		if err != nil {
			t.Fatalf("run %d: GetProfile: %v", run, err)
		}
		if len(profile.Providers) != 2 || profile.Providers[0].ID != alphaID || profile.Providers[1].ID != betaID {
			t.Fatalf("run %d: provider ids not converted: %+v", run, profile.Providers)
		}
		if profile.DefaultProviderID == nil || *profile.DefaultProviderID != betaID {
			t.Fatalf("run %d: default = %v, want Beta", run, profile.DefaultProviderID)
		}

		sessions := sessionsinfra.NewSQLiteRepository(storage.SessionDBName)
		if got, err := sessions.GetSessionProvider("claude", "bound-to-alpha"); err != nil || got != alphaID {
			t.Fatalf("run %d: session bound to Alpha = %q err=%v", run, got, err)
		}
		// 指向已删除供应商的绑定换算后仍是悬空标识，由 relay 启动对账解除，永远不会解析到别的供应商。
		if got, err := sessions.GetSessionProvider("claude", "bound-to-deleted"); err != nil || got != ghostID {
			t.Fatalf("run %d: session bound to Ghost = %q err=%v", run, got, err)
		}

		// 启动后台维护与这里的直接调用可能并发，回填对同一行是幂等的。
		if err := observabilityinfra.RunRequestLogProviderMaintenance(); err != nil {
			t.Fatalf("run %d: provider backfill: %v", run, err)
		}
		logs, err := storage.DB(storage.RequestLogDBName)
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]kernel.ProviderID{"Alpha": alphaID, "Ghost": ghostID} {
			var got string
			if err := logs.QueryRow(`SELECT provider_id FROM request_log WHERE provider = ?`, name).Scan(&got); err != nil || got != want.String() {
				t.Fatalf("run %d: request_log %s provider_id = %q err=%v, want %q", run, name, got, err, want)
			}
		}

		if got := backupCount(t, dataDir); got != 1 {
			t.Fatalf("run %d: expected exactly one pre-migration backup, got %d", run, got)
		}
		if err := storage.CloseConnections(); err != nil {
			t.Fatal(err)
		}
	}
}

// 更早版本把 request_log 放在 app.db：目标表多了 provider_id 列，搬迁按共有列名拷贝，
// 不能因列数不符而失败，搬过来的行随后由回填补上标识。
func TestInitializeMovesPreSplitRequestLogWithExtraColumns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Cleanup(func() { _ = storage.CloseConnections() })
	dataDir, err := storage.AppDataDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE request_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT, platform TEXT, model TEXT, provider TEXT, http_code INTEGER,
			input_tokens INTEGER, output_tokens INTEGER, cache_create_tokens INTEGER, cache_read_tokens INTEGER,
			reasoning_tokens INTEGER, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
		INSERT INTO request_log(platform, model, provider, http_code) VALUES ('claude', 'm', 'Alpha', 200);
	`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	if err := NewInitializer().Initialize(); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if err := observabilityinfra.RunRequestLogProviderMaintenance(); err != nil {
		t.Fatalf("provider backfill: %v", err)
	}
	logs, err := storage.DB(storage.RequestLogDBName)
	if err != nil {
		t.Fatal(err)
	}
	var provider, providerID string
	if err := logs.QueryRow(`SELECT provider, provider_id FROM request_log`).Scan(&provider, &providerID); err != nil {
		t.Fatalf("moved row missing: %v", err)
	}
	if provider != "Alpha" || providerID != kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha").String() {
		t.Fatalf("moved row = %q/%q", provider, providerID)
	}
}
