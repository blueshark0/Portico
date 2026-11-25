package infrastructure

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"portico/internal/routing/domain"
	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

// v1ProfileSchema 是 v1.0.0 运行过自身 EnsureSchema 后的 app.db 形态（整数 ID）。
const v1ProfileSchema = `
	CREATE TABLE route_profiles (
		platform TEXT PRIMARY KEY,
		default_provider_id INTEGER NULL,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE providers (
		platform TEXT NOT NULL,
		id INTEGER NOT NULL,
		name TEXT NOT NULL,
		api_url TEXT NOT NULL DEFAULT '',
		api_key TEXT NOT NULL DEFAULT '',
		official_site TEXT NOT NULL DEFAULT '',
		tint TEXT NOT NULL DEFAULT '',
		accent TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 0,
		position INTEGER NOT NULL,
		supported_models_json TEXT NOT NULL DEFAULT '{}',
		model_mapping_json TEXT NOT NULL DEFAULT '{}',
		model_mapping_schemes_json TEXT NOT NULL DEFAULT '[]',
		active_model_mapping_scheme TEXT NOT NULL DEFAULT '',
		request_body_replacements_json TEXT NOT NULL DEFAULT '[]',
		proxy_mode TEXT NOT NULL DEFAULT '',
		proxy_url TEXT NOT NULL DEFAULT '',
		insecure_skip_verify INTEGER NOT NULL DEFAULT 0,
		archived INTEGER NOT NULL DEFAULT 0,
		archived_at DATETIME NULL,
		PRIMARY KEY(platform, id),
		UNIQUE(platform, name)
	);
	CREATE TABLE schema_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	CREATE INDEX idx_providers_platform_position ON providers(platform, position ASC);
`

func openV1ProfileDB(t *testing.T, seed string) (*sql.DB, string, string) {
	t.Helper()
	dbName := "routing_identity_" + t.Name()
	dir := t.TempDir()
	db := openRoutingTestDB(t, dbName, filepath.Join(dir, "app.db"))
	if _, err := db.Exec(v1ProfileSchema + seed); err != nil {
		t.Fatalf("seed v1 schema: %v", err)
	}
	return db, dbName, dir
}

func columnType(t *testing.T, db *sql.DB, table, column string) string {
	t.Helper()
	var value string
	if err := db.QueryRow(`SELECT type FROM pragma_table_info('`+table+`') WHERE name = ?`, column).Scan(&value); err != nil {
		t.Fatalf("column type %s.%s: %v", table, column, err)
	}
	return value
}

func backupFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, ProviderIdentityBackupDirName))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read backup dir: %v", err)
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		files = append(files, filepath.Join(dir, ProviderIdentityBackupDirName, entry.Name()))
	}
	return files
}

func TestMigrateProviderIdentityConvertsV1Profiles(t *testing.T) {
	db, dbName, dir := openV1ProfileDB(t, `
		INSERT INTO providers(platform, id, name, api_url, api_key, position, model_mapping_schemes_json, archived, archived_at) VALUES
			('claude', 1, 'Alpha', 'https://alpha.example', 'sk-alpha', 1, '[]', 0, NULL),
			('claude', 2, 'Beta', 'https://beta.example', 'sk-beta', 2,
				'[{"name":"Copied","mapping":{"a":"b"},"copiedFromProviderId":1,"copiedFromProviderName":"Alpha","copiedFromSchemeName":"Src"},' ||
				'{"name":"Orphan","mapping":{"c":"d"},"copiedFromProviderId":99,"copiedFromProviderName":"Deleted","copiedFromSchemeName":"Old"},' ||
				'{"name":"Plain","mapping":{"e":"f"}}]', 0, NULL),
			('claude', 3, 'Gamma', 'https://gamma.example', 'sk-gamma', 3, '[]', 1, '2026-01-02 03:04:05'),
			('codex', 1, 'Alpha', 'https://alpha.example', 'sk-codex', 1, '[]', 0, NULL);
		INSERT INTO route_profiles(platform, default_provider_id) VALUES ('claude', 2), ('codex', 5), ('gemini', NULL);
	`)
	store := NewSQLiteStoreWithDBName(dbName)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}

	if got := columnType(t, db, "providers", "id"); got != "TEXT" {
		t.Fatalf("providers.id type = %s, want TEXT", got)
	}
	if got := columnType(t, db, "route_profiles", "default_provider_id"); got != "TEXT" {
		t.Fatalf("route_profiles.default_provider_id type = %s, want TEXT", got)
	}

	ctx := context.Background()
	alphaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha")
	betaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Beta")
	gammaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Gamma")
	claude, err := store.GetProfile(ctx, kernel.PlatformClaude)
	if err != nil {
		t.Fatalf("GetProfile claude: %v", err)
	}
	if len(claude.Providers) != 3 {
		t.Fatalf("expected 3 claude providers, got %+v", claude.Providers)
	}
	for idx, want := range []kernel.ProviderID{alphaID, betaID, gammaID} {
		if claude.Providers[idx].ID != want {
			t.Fatalf("provider %d id = %s, want %s", idx, claude.Providers[idx].ID, want)
		}
	}
	if claude.DefaultProviderID == nil || *claude.DefaultProviderID != betaID {
		t.Fatalf("default provider = %v, want Beta %s", claude.DefaultProviderID, betaID)
	}
	if got := claude.Providers[0].EffectiveAPIKey(); got != "sk-alpha" {
		t.Fatalf("API key lost during migration: %q", got)
	}
	gamma := claude.Providers[2]
	if !gamma.Archived || gamma.ArchivedAt == nil || gamma.ArchivedAt.Year() != 2026 {
		t.Fatalf("archived state lost during migration: %+v", gamma)
	}

	schemes := claude.Providers[1].ModelMappingSchemes
	if len(schemes) != 3 {
		t.Fatalf("expected 3 schemes, got %+v", schemes)
	}
	if schemes[0].CopiedFromProviderID != alphaID || schemes[0].CopiedFromProviderName != "Alpha" {
		t.Fatalf("copied-from id not translated: %+v", schemes[0])
	}
	if schemes[1].CopiedFromProviderID != "" || schemes[1].CopiedFromProviderName != "Deleted" ||
		schemes[1].CopiedFromSchemeName != "Old" {
		t.Fatalf("orphan copied-from must drop id but keep display name: %+v", schemes[1])
	}
	if schemes[2].Mapping["e"] != "f" {
		t.Fatalf("unrelated scheme changed: %+v", schemes[2])
	}

	codex, err := store.GetProfile(ctx, kernel.PlatformCodex)
	if err != nil {
		t.Fatalf("GetProfile codex: %v", err)
	}
	codexAlpha := kernel.LegacyProviderID(kernel.PlatformCodex, "Alpha")
	if len(codex.Providers) != 1 || codex.Providers[0].ID != codexAlpha || codexAlpha == alphaID {
		t.Fatalf("同平台内的整数 ID 相同、同名，跨平台仍须得到不同标识: %+v", codex.Providers)
	}
	if codex.DefaultProviderID != nil {
		t.Fatalf("default pointing to a missing row must become nil, got %v", *codex.DefaultProviderID)
	}

	// 新表的 UNIQUE(id) 让跨平台重复标识在落库时失败。
	if _, err := db.Exec(`INSERT INTO providers(platform, id, name, position) VALUES ('gemini', ?, 'Dup', 1)`, alphaID.String()); err == nil {
		t.Fatal("expected UNIQUE(id) to reject a duplicate id on another platform")
	}
	var indexCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_providers_platform_position'`).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("position index missing after rebuild: count=%d err=%v", indexCount, err)
	}

	backups := backupFiles(t, dir)
	if len(backups) != 1 {
		t.Fatalf("expected exactly one backup, got %v", backups)
	}
	info, err := os.Stat(backups[0])
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("backup permission = %o, want 600", perm)
	}
	backupName := dbName + "_backup"
	backupDB := openRoutingTestDB(t, backupName, backups[0])
	if got := columnType(t, backupDB, "providers", "id"); got != "INTEGER" {
		t.Fatalf("backup must keep the pre-migration schema, id type = %s", got)
	}
	var backupRows int
	if err := backupDB.QueryRow(`SELECT COUNT(*) FROM providers`).Scan(&backupRows); err != nil || backupRows != 4 {
		t.Fatalf("backup rows = %d err=%v, want 4", backupRows, err)
	}
	_ = storage.CloseConnection(backupName)

	// 再次启动：形态已是新版，不重复迁移、不再备份、数据不变。
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("second EnsureSchema: %v", err)
	}
	if got := backupFiles(t, dir); len(got) != 1 {
		t.Fatalf("second start must not back up again, got %v", got)
	}
	again, err := store.GetProfile(ctx, kernel.PlatformClaude)
	if err != nil {
		t.Fatalf("GetProfile after second start: %v", err)
	}
	if again.Providers[1].ID != betaID || again.DefaultProviderID == nil || *again.DefaultProviderID != betaID {
		t.Fatalf("second start changed data: %+v", again)
	}
}

// 迁移失败时整个事务回滚：库仍是旧版本可以打开的形态，启动中止而不是带着半成品继续。
func TestMigrateProviderIdentityRollsBackOnFailure(t *testing.T) {
	db, dbName, _ := openV1ProfileDB(t, `
		INSERT INTO providers(platform, id, name, position, model_mapping_schemes_json) VALUES
			('claude', 1, 'Alpha', 1, '[]'),
			('claude', 2, 'Broken', 2, '[{"copiedFromProviderId":1,');
		INSERT INTO route_profiles(platform, default_provider_id) VALUES ('claude', 1);
	`)
	err := NewSQLiteStoreWithDBName(dbName).EnsureSchema()
	if err == nil || !strings.Contains(err.Error(), "迁移供应商标识失败") {
		t.Fatalf("expected identity migration failure, got %v", err)
	}
	if got := columnType(t, db, "providers", "id"); got != "INTEGER" {
		t.Fatalf("failed migration must roll back, providers.id type = %s", got)
	}
	if got := columnType(t, db, "route_profiles", "default_provider_id"); got != "INTEGER" {
		t.Fatalf("failed migration must roll back route_profiles, type = %s", got)
	}
	var defaultID, count int
	if err := db.QueryRow(`SELECT default_provider_id FROM route_profiles WHERE platform = 'claude'`).Scan(&defaultID); err != nil || defaultID != 1 {
		t.Fatalf("default provider changed by failed migration: %d err=%v", defaultID, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM providers`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("providers changed by failed migration: %d err=%v", count, err)
	}
	for _, table := range []string{"providers_next", "route_profiles_next"} {
		var leftovers int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, table).Scan(&leftovers); err != nil || leftovers != 0 {
			t.Fatalf("failed migration left %s behind: %d err=%v", table, leftovers, err)
		}
	}
}

func TestSQLiteStoreSaveProfileAllowsSwappingNames(t *testing.T) {
	dbName := "routing_test_" + t.Name()
	openRoutingTestDB(t, dbName, filepath.Join(t.TempDir(), "app.db"))
	store := NewSQLiteStoreWithDBName(dbName)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	ctx := context.Background()
	profile := domain.RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []domain.Provider{
			{ID: "p1", Name: "Alpha", Position: 1},
			{ID: "p2", Name: "Beta", Position: 2},
			{ID: "p3", Name: "Gamma", Position: 3},
		},
	}
	if _, err := store.SaveProfile(ctx, profile); err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	// 互换 + 链式改名：每一步单独看都会撞上 UNIQUE(platform, name)。
	profile.Providers[0].Name = "Beta"
	profile.Providers[1].Name = "Gamma"
	profile.Providers[2].Name = "Alpha"
	saved, err := store.SaveProfile(ctx, profile)
	if err != nil {
		t.Fatalf("rotate names: %v", err)
	}
	got := map[kernel.ProviderID]string{}
	for _, provider := range saved.Providers {
		got[provider.ID] = provider.Name
	}
	if got["p1"] != "Beta" || got["p2"] != "Gamma" || got["p3"] != "Alpha" {
		t.Fatalf("names not rotated by id: %+v", got)
	}
}
