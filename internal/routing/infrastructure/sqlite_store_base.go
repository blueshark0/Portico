package infrastructure

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"portico/internal/shared/storage"
)

const (
	legacyImportMetaKey             = "routing.legacy_imported"
	mappingSchemesMigratedMetaKey   = "routing.model_mapping_schemes_migrated"
	apiKeysMigratedMetaKey          = "routing.api_keys_migrated"
	providerIdentityMigratedMetaKey = "routing.provider_identity_migrated"
)

type SQLiteStore struct {
	dbName string
}

func NewSQLiteStore() *SQLiteStore {
	return &SQLiteStore{dbName: storage.CoreDBName}
}

func NewSQLiteStoreWithDBName(dbName string) *SQLiteStore {
	if dbName == "" {
		dbName = storage.CoreDBName
	}
	return &SQLiteStore{dbName: dbName}
}

func (s *SQLiteStore) EnsureSchema() error {
	db, err := storage.DB(s.dbName)
	if err != nil {
		return err
	}
	statements := []string{
		routeProfilesTableSQL("route_profiles"),
		providersTableSQL("providers"),
		`CREATE TABLE IF NOT EXISTS app_preferences (
				id INTEGER PRIMARY KEY CHECK (id = 1),
				show_heatmap INTEGER NOT NULL DEFAULT 1,
				show_home_title INTEGER NOT NULL DEFAULT 1,
				proxy_enabled INTEGER NOT NULL DEFAULT 0,
				proxy_url TEXT NOT NULL DEFAULT '',
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			)`,
		`CREATE TABLE IF NOT EXISTS schema_meta (
				key TEXT PRIMARY KEY,
				value TEXT NOT NULL
			)`,
		providersPositionIndexSQL,
	}
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	if err := ensureAppPreferencesColumns(db); err != nil {
		return err
	}
	if err := ensureProviderColumns(db); err != nil {
		return err
	}
	if err := migrateAPIKeys(db); err != nil {
		return err
	}
	if err := migrateModelMappingSchemes(db); err != nil {
		return err
	}
	// 必须在补列与旧回填之后执行：重建表时按完整列集拷贝。
	if err := migrateProviderIdentity(db); err != nil {
		return fmt.Errorf("迁移供应商标识失败: %w", err)
	}
	if _, err := db.Exec(`INSERT INTO app_preferences (id, show_heatmap, show_home_title, proxy_enabled, proxy_url)
			VALUES (1, 1, 1, 0, '')
			ON CONFLICT(id) DO NOTHING`); err != nil {
		return err
	}
	return nil
}

const providersPositionIndexSQL = `CREATE INDEX IF NOT EXISTS idx_providers_platform_position ON providers(platform, position ASC)`

// providersTableSQL 是 providers 表的唯一定义，新建与标识迁移重建共用；
// table 只能传编译期常量。id 是 kernel.ProviderID（UUID 文本），全局唯一：
// UNIQUE(id) 让跨平台的重复标识在落库时直接失败。
func providersTableSQL(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + table + ` (
			platform TEXT NOT NULL,
			id TEXT NOT NULL,
			name TEXT NOT NULL,
			api_url TEXT NOT NULL DEFAULT '',
			api_key TEXT NOT NULL DEFAULT '',
			api_keys_json TEXT NOT NULL DEFAULT '[]',
			active_api_key_id TEXT NOT NULL DEFAULT '',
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
			UNIQUE(id),
			UNIQUE(platform, name)
		)`
}

// providerDataColumns 是 providers 表除 platform/id 之外的全部列，供标识迁移按列名拷贝。
var providerDataColumns = []string{
	"name", "api_url", "api_key", "api_keys_json", "active_api_key_id", "official_site", "tint", "accent", "enabled",
	"position", "supported_models_json", "model_mapping_json", "model_mapping_schemes_json", "active_model_mapping_scheme",
	"request_body_replacements_json", "proxy_mode", "proxy_url", "insecure_skip_verify", "archived", "archived_at",
}

func routeProfilesTableSQL(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + table + ` (
			platform TEXT PRIMARY KEY,
			default_provider_id TEXT NULL,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`
}

func ensureAppPreferencesColumns(db *sql.DB) error {
	return storage.EnsureColumns(db, "app_preferences", []storage.ColumnDef{
		{Name: "proxy_enabled", Definition: "INTEGER NOT NULL DEFAULT 0"},
		{Name: "proxy_url", Definition: "TEXT NOT NULL DEFAULT ''"},
	})
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func ensureProviderColumns(db *sql.DB) error {
	return storage.EnsureColumns(db, "providers", []storage.ColumnDef{
		{Name: "proxy_mode", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "proxy_url", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "request_body_replacements_json", Definition: "TEXT NOT NULL DEFAULT '[]'"},
		{Name: "insecure_skip_verify", Definition: "INTEGER NOT NULL DEFAULT 0"},
		{Name: "archived", Definition: "INTEGER NOT NULL DEFAULT 0"},
		{Name: "archived_at", Definition: "DATETIME NULL"},
		{Name: "api_keys_json", Definition: "TEXT NOT NULL DEFAULT '[]'"},
		{Name: "active_api_key_id", Definition: "TEXT NOT NULL DEFAULT ''"},
		{Name: "model_mapping_schemes_json", Definition: "TEXT NOT NULL DEFAULT '[]'"},
		{Name: "active_model_mapping_scheme", Definition: "TEXT NOT NULL DEFAULT ''"},
	})
}

func encodeJSONMap[T any](value T) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func decodeJSONMap[T any](raw string, target *T) error {
	if raw == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return fmt.Errorf("decode json map: %w", err)
	}
	return nil
}

func queryDB(dbName string) (*sql.DB, error) {
	return storage.DB(dbName)
}
