package infrastructure

import (
	"context"
	"database/sql"
	"strings"

	"portico/internal/routing/domain"
)

// migrateAPIKeys 一次性把旧版单密钥配置回填为稳定的 legacy 条目。
// 完成标记用于区分旧数据与用户后来主动清空的集合，重启时绝不能复活密钥。
func migrateAPIKeys(db *sql.DB) error {
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var marker string
	err = tx.QueryRowContext(ctx, `SELECT value FROM schema_meta WHERE key = ?`, apiKeysMigratedMetaKey).Scan(&marker)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil && marker == "1" {
		return nil
	}

	rows, err := tx.QueryContext(ctx, `SELECT platform, id, api_key, api_keys_json FROM providers`)
	if err != nil {
		return err
	}
	type legacyRow struct {
		platform    string
		providerID  string // 旧库为整数、新库为 UUID 文本，统一按文本读取
		apiKey      string
		apiKeysJSON string
	}
	legacyRows := make([]legacyRow, 0)
	for rows.Next() {
		var row legacyRow
		if err := rows.Scan(&row.platform, &row.providerID, &row.apiKey, &row.apiKeysJSON); err != nil {
			_ = rows.Close()
			return err
		}
		legacyRows = append(legacyRows, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	for _, row := range legacyRows {
		apiKeysJSON := strings.TrimSpace(row.apiKeysJSON)
		if apiKeysJSON != "" && apiKeysJSON != "[]" && apiKeysJSON != "null" {
			continue
		}
		keys := []domain.ProviderAPIKey{}
		activeID := ""
		value := strings.TrimSpace(row.apiKey)
		if value != "" {
			keys = append(keys, domain.ProviderAPIKey{ID: "legacy", Value: value})
			activeID = "legacy"
		}
		encoded, err := encodeJSONMap(keys)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE providers
			SET api_keys_json = ?, active_api_key_id = ?, api_key = ?
			WHERE platform = ? AND id = ?`, encoded, activeID, value, row.platform, row.providerID); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_meta(key, value) VALUES (?, '1')
		ON CONFLICT(key) DO UPDATE SET value = '1'`, apiKeysMigratedMetaKey); err != nil {
		return err
	}
	return tx.Commit()
}
