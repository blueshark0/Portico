package infrastructure

import (
	"strings"

	observabilitydomain "portico/internal/observability/domain"
)

// ListSessionRequestLogs 返回会话仍保留的全部结构化日志，供前端按日筛选，不含原始请求或响应体。
func (q *SQLiteQueries) ListSessionRequestLogs(platform string, sessionID string) ([]observabilitydomain.RequestLog, error) {
	platform = strings.TrimSpace(platform)
	sessionID = strings.TrimSpace(sessionID)
	if platform == "" || sessionID == "" {
		return []observabilitydomain.RequestLog{}, nil
	}
	db, err := q.readDB()
	if err != nil {
		return nil, err
	}
	logs, err := q.queryRequestLogs(db,
		"SELECT "+requestLogSelectColumns+" FROM request_log WHERE platform = ? AND session_id = ? ORDER BY id DESC",
		platform,
		sessionID,
	)
	if err != nil {
		if isNoSuchTableErr(err) {
			return []observabilitydomain.RequestLog{}, nil
		}
		return nil, err
	}
	return logs, nil
}
