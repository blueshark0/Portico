package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"portico/internal/shared/kernel"
)

// ProviderIdentityBackupDirName 是标识迁移前整库备份所在的子目录（与 app.db 同级）。
const ProviderIdentityBackupDirName = "backups"

// 旧整数 ID 可能复用或跨设备重复，旧版名称则在平台内唯一且不可改。
// 按平台和名称换算，各数据库和 v1 快照可独立生成相同的供应商标识。
func migrateProviderIdentity(db *sql.DB) error {
	legacy, err := providersUseLegacyIntegerIDs(db)
	if err != nil || !legacy {
		return err
	}
	// 旧版本无法读取新标识，须在重建事务开始前备份整库。
	backupPath, err := backupBeforeProviderIdentityMigration(db)
	if err != nil {
		return fmt.Errorf("迁移前备份失败: %w", err)
	}

	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// 转换默认供应商需要从旧表按整数 ID 查名称，必须在替换供应商表前完成。
	legacyRows, err := loadLegacyProviderIdentities(ctx, tx)
	if err != nil {
		return err
	}
	if err := rebuildRouteProfilesWithStableIDs(ctx, tx); err != nil {
		return err
	}
	if err := rebuildProvidersWithStableIDs(ctx, tx, legacyRows); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE temp.provider_identity_map`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		providerIdentityMigratedMetaKey, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[INFO] 已将 %d 个供应商迁移为稳定标识，迁移前备份: %s\n", len(legacyRows), backupPath)
	return nil
}

// 按实际列类型判断是否需要迁移，确保手动换回旧库后也能重新迁移。
func providersUseLegacyIntegerIDs(db *sql.DB) (bool, error) {
	var columnType string
	err := db.QueryRow(`SELECT type FROM pragma_table_info('providers') WHERE name = 'id'`).Scan(&columnType)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(columnType), "INTEGER"), nil
}

// 整库副本包含 API Key，仅允许文件所有者读写。没有文件路径的数据库跳过备份。
func backupBeforeProviderIdentityMigration(db *sql.DB) (string, error) {
	var file string
	if err := db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil {
		return "", err
	}
	if file == "" {
		return "", nil
	}
	dir := filepath.Join(filepath.Dir(file), ProviderIdentityBackupDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	base := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	target := filepath.Join(dir, fmt.Sprintf("%s.before-provider-identity.%s.db", base, time.Now().Format("20060102-150405.000")))
	if _, err := db.Exec(`VACUUM INTO ?`, target); err != nil {
		return "", err
	}
	if err := os.Chmod(target, 0o600); err != nil {
		return "", err
	}
	return target, nil
}

type legacyProviderRow struct {
	platform string
	oldID    string // 旧整数 ID 的文本形式，只用于翻译方案来源字段
	name     string
	newID    kernel.ProviderID
}

// 临时表沿用旧库中唯一的平台和名称组合，旧整数 ID 另存于 Go 中供方案迁移使用。
func loadLegacyProviderIdentities(ctx context.Context, tx *sql.Tx) ([]legacyProviderRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT platform, CAST(id AS TEXT), name FROM providers`)
	if err != nil {
		return nil, err
	}
	legacyRows := make([]legacyProviderRow, 0)
	for rows.Next() {
		var row legacyProviderRow
		if err := rows.Scan(&row.platform, &row.oldID, &row.name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		row.newID = kernel.LegacyProviderID(kernel.Platform(row.platform), row.name)
		legacyRows = append(legacyRows, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE provider_identity_map (
			platform TEXT NOT NULL,
			name TEXT NOT NULL,
			new_id TEXT NOT NULL,
			PRIMARY KEY(platform, name)
		)`); err != nil {
		return nil, err
	}
	for _, row := range legacyRows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO temp.provider_identity_map(platform, name, new_id) VALUES (?, ?, ?)`,
			row.platform, row.name, row.newID.String()); err != nil {
			return nil, err
		}
	}
	return legacyRows, nil
}

func rebuildProvidersWithStableIDs(ctx context.Context, tx *sql.Tx, legacyRows []legacyProviderRow) error {
	columns, err := existingProviderDataColumns(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS providers_next`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, providersTableSQL("providers_next")); err != nil {
		return err
	}
	selected := make([]string, 0, len(columns))
	for _, column := range columns {
		selected = append(selected, "p."+column)
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO providers_next(platform, id, `+strings.Join(columns, ", ")+`)
		SELECT p.platform, m.new_id, `+strings.Join(selected, ", ")+`
		FROM providers p
		JOIN temp.provider_identity_map m ON m.platform = p.platform AND m.name = p.name`)
	if err != nil {
		return err
	}
	copied, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if int(copied) != len(legacyRows) {
		return fmt.Errorf("供应商标识迁移只拷贝了 %d/%d 行", copied, len(legacyRows))
	}

	if err := rewriteCopiedFromProviderIDs(ctx, tx, legacyRows); err != nil {
		return err
	}

	for _, stmt := range []string{
		`DROP TABLE providers`,
		`ALTER TABLE providers_next RENAME TO providers`,
		providersPositionIndexSQL,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// 只复制新旧表共有的数据列，让旧版缺少的列使用新表默认值。
func existingProviderDataColumns(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info('providers')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	present := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		present[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	columns := make([]string, 0, len(providerDataColumns))
	for _, column := range providerDataColumns {
		if _, ok := present[column]; ok {
			columns = append(columns, column)
		}
	}
	return columns, nil
}

// 新版方案按字符串解码来源标识，旧整数 ID 必须按同平台的供应商换算。
// 找不到来源时仅移除标识，保留界面展示用的名称。
func rewriteCopiedFromProviderIDs(ctx context.Context, tx *sql.Tx, legacyRows []legacyProviderRow) error {
	newIDs := make(map[[2]string]kernel.ProviderID, len(legacyRows))
	for _, row := range legacyRows {
		newIDs[[2]string{row.platform, row.oldID}] = row.newID
	}
	rows, err := tx.QueryContext(ctx, `SELECT platform, id, model_mapping_schemes_json FROM providers_next
		WHERE model_mapping_schemes_json LIKE '%copiedFromProviderId%'`)
	if err != nil {
		return err
	}
	type pendingUpdate struct {
		platform, id, schemesJSON string
	}
	updates := make([]pendingUpdate, 0)
	for rows.Next() {
		var platform, id, raw string
		if err := rows.Scan(&platform, &id, &raw); err != nil {
			_ = rows.Close()
			return err
		}
		var schemes []map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &schemes); err != nil {
			_ = rows.Close()
			return fmt.Errorf("解析供应商 %s/%s 的映射方案失败: %w", platform, id, err)
		}
		changed := false
		for _, scheme := range schemes {
			value, ok := scheme["copiedFromProviderId"]
			if !ok {
				continue
			}
			trimmed := strings.TrimSpace(string(value))
			if strings.HasPrefix(trimmed, `"`) {
				continue // 已是新格式
			}
			changed = true
			if newID, found := newIDs[[2]string{platform, trimmed}]; found {
				encoded, err := json.Marshal(newID)
				if err != nil {
					_ = rows.Close()
					return err
				}
				scheme["copiedFromProviderId"] = encoded
			} else {
				delete(scheme, "copiedFromProviderId")
			}
		}
		if !changed {
			continue
		}
		encoded, err := json.Marshal(schemes)
		if err != nil {
			_ = rows.Close()
			return err
		}
		updates = append(updates, pendingUpdate{platform: platform, id: id, schemesJSON: string(encoded)})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, update := range updates {
		if _, err := tx.ExecContext(ctx, `UPDATE providers_next SET model_mapping_schemes_json = ? WHERE platform = ? AND id = ?`,
			update.schemesJSON, update.platform, update.id); err != nil {
			return err
		}
	}
	return nil
}

// 默认供应商已不存在时用左连接将其标识置空，避免配置校验失败。
func rebuildRouteProfilesWithStableIDs(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS route_profiles_next`,
		routeProfilesTableSQL("route_profiles_next"),
		`INSERT INTO route_profiles_next(platform, default_provider_id, updated_at)
			SELECT r.platform, m.new_id, r.updated_at
			FROM route_profiles r
			LEFT JOIN providers p ON p.platform = r.platform AND p.id = r.default_provider_id
			LEFT JOIN temp.provider_identity_map m ON m.platform = p.platform AND m.name = p.name`,
		`DROP TABLE route_profiles`,
		`ALTER TABLE route_profiles_next RENAME TO route_profiles`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}
