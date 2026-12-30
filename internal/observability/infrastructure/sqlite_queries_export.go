package infrastructure

import (
	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/kernel"
)

const requestLogExportMaxRows = 5000

// ExportRequestLogs 用单条查询读取同一快照，避免并发写入导致分页导出重复行。
func (q *SQLiteQueries) ExportRequestLogs(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string) ([]observabilitydomain.RequestLog, error) {
	db, err := q.readDB()
	if err != nil {
		return nil, err
	}
	where, args := requestLogListWhere(platform, providerID, rangeKey, costTier, httpStatus)
	args = append(args, requestLogExportMaxRows)
	items, err := q.queryRequestLogs(db, "SELECT "+requestLogSelectColumns+" FROM request_log"+where+" ORDER BY created_at DESC, id DESC LIMIT ?", args...)
	if isNoSuchTableErr(err) {
		return []observabilitydomain.RequestLog{}, nil
	}
	return items, err
}
