package bootstrap

import (
	"database/sql"
	"fmt"
	"strings"

	observabilityinfra "portico/internal/observability/infrastructure"
	"portico/internal/shared/storage"
)

func migrateLegacyTables(srcDBName, destDBName, destPath, table string) error {
	if destPath == "" {
		return fmt.Errorf("目标数据库路径为空: %s", table)
	}
	srcDB, err := storage.DB(srcDBName)
	if err != nil {
		return err
	}
	destDB, err := storage.DB(destDBName)
	if err != nil {
		return err
	}
	exists, err := sqliteTableExists(srcDB, table)
	if err != nil || !exists {
		return err
	}
	destRows, err := sqliteRowCount(destDB, table)
	if err != nil {
		return err
	}
	if destRows > 0 {
		return nil
	}
	srcRows, err := sqliteRowCount(srcDB, table)
	if err != nil {
		return err
	}
	if srcRows == 0 {
		return nil
	}

	alias := fmt.Sprintf("%s_migrate", table)
	if err := attachDatabase(srcDB, alias, destPath); err != nil {
		return err
	}
	defer detachDatabase(srcDB, alias)

	// 按两表共有的列名拷贝，不能用按位置的 SELECT *：目标表此后新增的列
	// （如 request_log.provider_id）会让列数对不上，或把值错位写进别的列。
	// 目标表独有的列取默认值，由各自的回填逻辑补齐。app.db 连接池只有一个连接，
	// ATTACH 对后续查询可见。
	columns, err := sharedColumns(srcDB, alias, table)
	if err != nil {
		return err
	}
	if len(columns) == 0 {
		return nil
	}
	list := strings.Join(columns, ", ")
	if _, err := srcDB.Exec(fmt.Sprintf("INSERT INTO %s.%s (%s) SELECT %s FROM main.%s", alias, table, list, list, table)); err != nil {
		return err
	}
	return nil
}

// sharedColumns 返回 main.table 与 alias.table 都有的列（按源表顺序，已加引号）。
func sharedColumns(db *sql.DB, alias, table string) ([]string, error) {
	destColumns, err := tableColumns(db, alias, table)
	if err != nil {
		return nil, err
	}
	srcColumns, err := tableColumns(db, "main", table)
	if err != nil {
		return nil, err
	}
	present := make(map[string]struct{}, len(destColumns))
	for _, column := range destColumns {
		present[column] = struct{}{}
	}
	shared := make([]string, 0, len(srcColumns))
	for _, column := range srcColumns {
		if _, ok := present[column]; ok {
			shared = append(shared, `"`+strings.ReplaceAll(column, `"`, `""`)+`"`)
		}
	}
	return shared, nil
}

func tableColumns(db *sql.DB, schema, table string) ([]string, error) {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?, ?)`, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	return columns, rows.Err()
}

func sqliteTableExists(db *sql.DB, table string) (bool, error) {
	var count int
	err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func sqliteRowCount(db *sql.DB, table string) (int64, error) {
	var count int64
	if err := db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", table)).Scan(&count); err != nil {
		if isNoSuchTableErr(err) {
			return 0, nil
		}
		return 0, err
	}
	return count, nil
}

func attachDatabase(db *sql.DB, alias, path string) error {
	if alias == "" || path == "" {
		return fmt.Errorf("attach 参数无效")
	}
	escaped := strings.ReplaceAll(path, "'", "''")
	_, err := db.Exec(fmt.Sprintf("ATTACH DATABASE '%s' AS %s", escaped, alias))
	return err
}

func detachDatabase(db *sql.DB, alias string) {
	if alias == "" {
		return
	}
	_, _ = db.Exec(fmt.Sprintf("DETACH DATABASE %s", alias))
}

func isNoSuchTableErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "no such table")
}

func ensureRequestLogSchema(dbName string) error {
	db, err := storage.DB(dbName)
	if err != nil {
		return err
	}
	return observabilityinfra.EnsureRequestLogTableWithDB(db)
}
