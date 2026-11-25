package infrastructure

import (
	"context"
	"database/sql"

	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

// migrateSessionBindingsToProviderIDs 把按供应商名称记录的旧绑定换成稳定标识。
//
// 旧版本禁止改名、名称在平台内唯一，按 kernel.LegacyProviderID(平台, 名称) 换算即可
// 得到与 app.db 迁移相同的标识，全程不需要读 app.db。换算出的标识若已没有对应的
// 供应商（旧绑定指向早已删除的供应商），由启动对账统一解除。
//
// 判定依据是表的实际形态（存在 provider_name 列）；重建在单个事务内完成，
// 时间列与可见性在 SQL 内原样拷贝，不经过 Go 往返。
func migrateSessionBindingsToProviderIDs(db *sql.DB) error {
	legacy, err := sessionBindingsUseProviderNames(db)
	if err != nil || !legacy {
		return err
	}
	// 更早的旧表没有 hidden 列，先补齐再统一拷贝。
	if err := storage.EnsureColumns(db, "session_provider_binding", []storage.ColumnDef{
		{Name: "hidden", Definition: "INTEGER NOT NULL DEFAULT 0"},
	}); err != nil {
		return err
	}

	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT platform, provider_name FROM session_provider_binding WHERE provider_name <> ''`)
	if err != nil {
		return err
	}
	type legacyKey struct{ platform, name string }
	keys := make([]legacyKey, 0)
	for rows.Next() {
		var key legacyKey
		if err := rows.Scan(&key.platform, &key.name); err != nil {
			_ = rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE session_provider_identity_map (
			platform TEXT NOT NULL,
			name TEXT NOT NULL,
			provider_id TEXT NOT NULL,
			PRIMARY KEY(platform, name)
		)`); err != nil {
		return err
	}
	for _, key := range keys {
		providerID := kernel.LegacyProviderID(kernel.Platform(key.platform), key.name)
		if _, err := tx.ExecContext(ctx, `INSERT INTO temp.session_provider_identity_map(platform, name, provider_id) VALUES (?, ?, ?)`,
			key.platform, key.name, providerID.String()); err != nil {
			return err
		}
	}

	// 名称为空的行无从换算，JOIN 时自然丢弃。
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS session_provider_binding_next`,
		sessionBindingTableSQL("session_provider_binding_next"),
		`INSERT INTO session_provider_binding_next (platform, session_id, provider_id, last_success_at, created_at, hidden)
			SELECT b.platform, b.session_id, m.provider_id, b.last_success_at, b.created_at, b.hidden
			FROM session_provider_binding b
			JOIN temp.session_provider_identity_map m ON m.platform = b.platform AND m.name = b.provider_name`,
		`DROP TABLE session_provider_binding`,
		`ALTER TABLE session_provider_binding_next RENAME TO session_provider_binding`,
		`DROP TABLE temp.session_provider_identity_map`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func sessionBindingsUseProviderNames(db *sql.DB) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('session_provider_binding') WHERE name = 'provider_name'`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}
