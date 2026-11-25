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

// migrateProviderIdentity 把旧版本的整数供应商 ID 换成稳定的 kernel.ProviderID。
//
// 旧整数 ID 由前端按 max+1 生成：删除后会被复用，两台设备也会各自生成相同的 ID；
// 会话绑定与请求日志则只认名称。旧版本禁止改名、名称在平台内唯一，所以名称就是
// 旧数据事实上的标识，这里按 kernel.LegacyProviderID(平台, 名称) 换算。sessions、
// request_log 与 v1 云端快照各自独立换算，得到的是同一个标识，彼此不需要读对方的库。
//
// 判定依据是库的实际形态（providers.id 仍为 INTEGER），不是完成标记，因此用户手工
// 放回旧库文件也会重新收敛。重建在单个事务内完成，失败回滚后库仍是旧版本可用的形态；
// 升级后旧版本无法再打开这个库，所以事务前先把整库备份到同目录的 backups/。
func migrateProviderIdentity(db *sql.DB) error {
	legacy, err := providersUseLegacyIntegerIDs(db)
	if err != nil || !legacy {
		return err
	}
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

	// 顺序不能换：默认供应商的翻译要经旧 providers 表（旧 ID → 名称），
	// 所以 route_profiles 必须在 providers 换表之前重建。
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

// backupBeforeProviderIdentityMigration 用 VACUUM INTO 生成一致的整库副本。
// 副本包含 API Key，因此权限收紧为 0600。内存库没有需要保护的数据，直接跳过。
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

// loadLegacyProviderIdentities 读出旧行并按 (平台, 名称) 换算新标识，写入事务内的临时映射表。
// 映射按 (平台, 名称) 关联：旧表 UNIQUE(platform, name) 保证一一对应，
// 旧整数 ID 也就不必经过 Go 往返，原样留在 SQL 里参与 JOIN。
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

// existingProviderDataColumns 返回旧表实际拥有的数据列。旧版本缺失的列
// 由新表的默认值补齐，拷贝不会因为历史表结构差异而失败。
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

// rewriteCopiedFromProviderIDs 把映射方案 JSON 里的来源整数 ID 翻译成新标识：
// 来源只可能是同平台的供应商；来源已被删除时去掉标识、保留展示用的来源名称。
// 不翻译的话，新代码按字符串解码这段 JSON 会直接失败。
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

// rebuildRouteProfilesWithStableIDs 经旧 providers 表把默认供应商的整数 ID 换成新标识；
// 默认指向已不存在的行时置空，与 Validate 的约束一致。必须在 providers 换表之前执行。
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
