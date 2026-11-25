package infrastructure

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	sessiondomain "portico/internal/sessions/domain"
	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

type SQLiteRepository struct {
	dbName string
}

func NewSQLiteRepository(dbName string) *SQLiteRepository {
	if dbName == "" {
		dbName = storage.SessionDBName
	}
	return &SQLiteRepository{dbName: dbName}
}

func (r *SQLiteRepository) EnsureSchema() error {
	db, err := storage.DB(r.dbName)
	if err != nil {
		return err
	}
	return ensureSessionBindingTableWithDB(db)
}

func (r *SQLiteRepository) GetSessionProvider(platform, sessionID string) (kernel.ProviderID, error) {
	if sessionID == "" {
		return "", nil
	}
	db, err := storage.DB(r.dbName)
	if err != nil {
		return "", fmt.Errorf("获取数据库连接失败: %w", err)
	}

	var providerID kernel.ProviderID
	var lastSuccessAt time.Time
	query := `SELECT provider_id, last_success_at
		FROM session_provider_binding
		WHERE platform = ? AND session_id = ?`

	err = db.QueryRow(query, platform, sessionID).Scan(&providerID, &lastSuccessAt)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("查询会话绑定失败: %w", err)
	}

	if isExpired(platform, lastSuccessAt) {
		if err := deleteSessionBinding(db, platform, sessionID); err != nil {
			log.Printf("[WARN] 删除过期会话失败: %v\n", err)
		}
		return "", nil
	}

	return providerID, nil
}

func (r *SQLiteRepository) BindSessionToProvider(platform, sessionID string, providerID kernel.ProviderID) error {
	if sessionID == "" || providerID.IsZero() {
		return nil
	}
	db, err := storage.DB(r.dbName)
	if err != nil {
		return fmt.Errorf("获取数据库连接失败: %w", err)
	}

	now := time.Now()
	// Codex 新绑定先标记为未分类（2），请求成功后再由 RecordSessionBackground
	// 归为主会话（0）或纯后台任务（1），避免后台任务短暂出现在列表中。
	// 其他平台没有后台任务分类，沿用历史行为，直接保持可见。
	initialVisibility := 0
	if platform == kernel.PlatformCodex.String() {
		initialVisibility = 2
	}
	query := `INSERT INTO session_provider_binding (platform, session_id, provider_id, last_success_at, created_at, hidden)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(platform, session_id)
		DO UPDATE SET provider_id = excluded.provider_id, last_success_at = excluded.last_success_at`

	if _, err := db.Exec(query, platform, sessionID, providerID.String(), now, now, initialVisibility); err != nil {
		return fmt.Errorf("绑定会话失败: %w", err)
	}
	return nil
}

func (r *SQLiteRepository) UpdateSessionSuccess(platform, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	db, err := storage.DB(r.dbName)
	if err != nil {
		return fmt.Errorf("获取数据库连接失败: %w", err)
	}
	query := `UPDATE session_provider_binding
		SET last_success_at = ?
		WHERE platform = ? AND session_id = ?`

	if _, err := db.Exec(query, time.Now(), platform, sessionID); err != nil {
		return fmt.Errorf("更新会话时间失败: %w", err)
	}
	return nil
}

func (r *SQLiteRepository) RecordSessionBackground(platform, sessionID string, background bool) error {
	if sessionID == "" {
		return nil
	}
	db, err := storage.DB(r.dbName)
	if err != nil {
		return fmt.Errorf("获取数据库连接失败: %w", err)
	}
	backgroundValue := 0
	if background {
		backgroundValue = 1
	}
	// 主会话可见性具有优先性：记忆提取等后台请求可能复用主会话 ID，
	// 不能把已确认的主会话重新隐藏；隐藏会话出现主请求时则恢复可见。
	query := `UPDATE session_provider_binding
		SET hidden = CASE
			WHEN ? = 0 THEN 0
			WHEN hidden = 0 THEN 0
			ELSE 1
		END
		WHERE platform = ? AND session_id = ?`
	if _, err := db.Exec(query, backgroundValue, platform, sessionID); err != nil {
		return fmt.Errorf("更新会话可见性失败: %w", err)
	}
	return nil
}

func (r *SQLiteRepository) CleanExpiredSessions() error {
	db, err := storage.DB(r.dbName)
	if err != nil {
		return fmt.Errorf("获取数据库连接失败: %w", err)
	}

	var totalDeleted int64
	now := time.Now()
	for _, platform := range kernel.AllPlatforms() {
		cutoff := now.Add(-platform.SessionTimeout())
		result, err := db.Exec(
			`DELETE FROM session_provider_binding WHERE platform = ? AND last_success_at < ?`,
			platform.String(),
			cutoff,
		)
		if err != nil {
			return fmt.Errorf("清理过期会话失败: %w", err)
		}
		if rows, err := result.RowsAffected(); err == nil {
			totalDeleted += rows
		}
	}
	if totalDeleted > 0 {
		log.Printf("[INFO] 清理了 %d 个过期会话\n", totalDeleted)
	}
	return nil
}

// ListSessionsBoundTo 不区分可见性与是否过期：供应商退役时这些绑定都要解除。
func (r *SQLiteRepository) ListSessionsBoundTo(platform string, providerIDs []kernel.ProviderID) ([]string, error) {
	if platform == "" || len(providerIDs) == 0 {
		return []string{}, nil
	}
	placeholders, args := providerIDArgs(platform, providerIDs)
	return r.querySessionIDs(`SELECT session_id FROM session_provider_binding
		WHERE platform = ? AND provider_id IN (`+placeholders+`)`, args...)
}

// ListSessionsNotBoundTo 返回指向 live 之外供应商的会话；live 为空时返回该平台全部会话。
func (r *SQLiteRepository) ListSessionsNotBoundTo(platform string, providerIDs []kernel.ProviderID) ([]string, error) {
	if platform == "" {
		return []string{}, nil
	}
	if len(providerIDs) == 0 {
		return r.querySessionIDs(`SELECT session_id FROM session_provider_binding WHERE platform = ?`, platform)
	}
	placeholders, args := providerIDArgs(platform, providerIDs)
	return r.querySessionIDs(`SELECT session_id FROM session_provider_binding
		WHERE platform = ? AND provider_id NOT IN (`+placeholders+`)`, args...)
}

func providerIDArgs(platform string, providerIDs []kernel.ProviderID) (string, []any) {
	args := make([]any, 0, len(providerIDs)+1)
	args = append(args, platform)
	for _, id := range providerIDs {
		args = append(args, id.String())
	}
	return strings.TrimSuffix(strings.Repeat("?, ", len(providerIDs)), ", "), args
}

func (r *SQLiteRepository) querySessionIDs(query string, args ...any) ([]string, error) {
	db, err := storage.DB(r.dbName)
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败: %w", err)
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询会话绑定失败: %w", err)
	}
	defer rows.Close()
	sessionIDs := make([]string, 0)
	for rows.Next() {
		var sessionID string
		if err := rows.Scan(&sessionID); err != nil {
			return nil, fmt.Errorf("扫描会话记录失败: %w", err)
		}
		sessionIDs = append(sessionIDs, sessionID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历会话记录失败: %w", err)
	}
	return sessionIDs, nil
}

func (r *SQLiteRepository) GetPlatformSessions(platform string) ([]sessiondomain.SessionBinding, error) {
	if platform == "" {
		return []sessiondomain.SessionBinding{}, nil
	}
	db, err := storage.DB(r.dbName)
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败: %w", err)
	}
	query := `SELECT platform, session_id, provider_id, last_success_at, created_at
		FROM session_provider_binding
		WHERE platform = ? AND hidden = 0
		ORDER BY last_success_at DESC, session_id ASC`
	return scanActiveSessions(db, query, platform)
}

// GetRecentPlatformSessions 取平台最近成功的 limit 条可见会话。过期条件下推到 SQL，
// 走 idx_session_cleanup，尚未被清理的过期行不必读出来再过滤。
func (r *SQLiteRepository) GetRecentPlatformSessions(platform string, limit int) ([]sessiondomain.SessionBinding, error) {
	if platform == "" || limit <= 0 {
		return []sessiondomain.SessionBinding{}, nil
	}
	db, err := storage.DB(r.dbName)
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败: %w", err)
	}
	query := `SELECT platform, session_id, provider_id, last_success_at, created_at
		FROM session_provider_binding
		WHERE platform = ? AND hidden = 0 AND last_success_at >= ?
		ORDER BY last_success_at DESC, session_id ASC
		LIMIT ?`
	cutoff := time.Now().Add(-kernel.Platform(platform).SessionTimeout())
	return scanActiveSessions(db, query, platform, cutoff, limit)
}

func (r *SQLiteRepository) UnbindSession(platform, sessionID string) error {
	db, err := storage.DB(r.dbName)
	if err != nil {
		return fmt.Errorf("获取数据库连接失败: %w", err)
	}
	if err := deleteSessionBinding(db, platform, sessionID); err != nil {
		return fmt.Errorf("解除会话绑定失败: %w", err)
	}
	return nil
}

func scanActiveSessions(db *sql.DB, query string, args ...any) ([]sessiondomain.SessionBinding, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询会话绑定失败: %w", err)
	}
	defer rows.Close()

	sessions := make([]sessiondomain.SessionBinding, 0)
	for rows.Next() {
		var session sessiondomain.SessionBinding
		if err := rows.Scan(
			&session.Platform,
			&session.SessionID,
			&session.ProviderID,
			&session.LastSuccessAt,
			&session.CreatedAt,
		); err != nil {
			log.Printf("[WARN] 扫描会话记录失败: %v\n", err)
			continue
		}
		if !isExpired(session.Platform, session.LastSuccessAt) {
			sessions = append(sessions, session)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历会话记录失败: %w", err)
	}
	return sessions, nil
}

// sessionBindingTableSQL 是 session_provider_binding 的唯一定义，新建与迁移重建共用；
// table 只能传编译期常量。
func sessionBindingTableSQL(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + table + ` (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		platform TEXT NOT NULL,
		session_id TEXT NOT NULL,
		provider_id TEXT NOT NULL,
		last_success_at DATETIME NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		hidden INTEGER NOT NULL DEFAULT 0,
		UNIQUE(platform, session_id)
	)`
}

func ensureSessionBindingTableWithDB(db *sql.DB) error {
	if err := migrateSessionBindingsToProviderIDs(db); err != nil {
		// 绑定只是一小时有效的粘滞提示，丢弃的代价是这些会话下一次请求改走默认
		// 供应商；为它阻断启动得不偿失。旧表删掉后按新结构重建。
		log.Printf("[WARN] 迁移会话绑定失败，丢弃旧绑定后重建: %v\n", err)
		if _, dropErr := db.Exec(`DROP TABLE IF EXISTS session_provider_binding`); dropErr != nil {
			return fmt.Errorf("迁移会话绑定失败且无法重建: %w", errors.Join(err, dropErr))
		}
	}
	if _, err := db.Exec(sessionBindingTableSQL("session_provider_binding")); err != nil {
		return err
	}
	if err := storage.EnsureColumns(db, "session_provider_binding", []storage.ColumnDef{
		{Name: "hidden", Definition: "INTEGER NOT NULL DEFAULT 0"},
	}); err != nil {
		return err
	}

	for _, stmt := range []string{
		"CREATE INDEX IF NOT EXISTS idx_session_lookup ON session_provider_binding(platform, session_id, last_success_at)",
		"CREATE INDEX IF NOT EXISTS idx_session_cleanup ON session_provider_binding(platform, last_success_at)",
		"CREATE INDEX IF NOT EXISTS idx_session_binding_provider ON session_provider_binding(platform, provider_id)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func isExpired(platform string, lastSuccessAt time.Time) bool {
	timeout := kernel.Platform(platform).SessionTimeout()
	return time.Since(lastSuccessAt) > timeout
}

func deleteSessionBinding(db *sql.DB, platform, sessionID string) error {
	_, err := db.Exec(`DELETE FROM session_provider_binding WHERE platform = ? AND session_id = ?`, platform, sessionID)
	return err
}
