package infrastructure

import (
	"context"
	"database/sql"
	"strings"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/kernel"
)

const requestLogSelectColumns = `
	id,
	COALESCE(platform, ''),
	COALESCE(model, ''),
	COALESCE(response_model, ''),
	COALESCE(provider, ''),
	COALESCE(provider_id, ''),
	COALESCE(session_id, ''),
	COALESCE(http_code, 0),
	COALESCE(input_tokens, 0),
	COALESCE(output_tokens, 0),
	COALESCE(cache_create_tokens, 0),
	COALESCE(cache_read_tokens, 0),
	COALESCE(reasoning_tokens, 0),
	COALESCE(created_at, ''),
	COALESCE(is_stream, 0),
	COALESCE(is_fast, 0),
	COALESCE(duration_sec, 0),
	COALESCE(ttft_sec, 0),
	COALESCE(total_cost, 0),
	COALESCE(has_pricing, 0),
	COALESCE(pricing_kind, ''),
	COALESCE(pricing_key, '')`

func (q *SQLiteQueries) ListRequestLogs(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string, page int, pageSize int) (observabilitydomain.RequestLogPage, error) {
	page, pageSize = normalizeRequestLogPagination(page, pageSize)
	result := observabilitydomain.RequestLogPage{
		Items:    []observabilitydomain.RequestLog{},
		Page:     page,
		PageSize: pageSize,
	}
	db, err := q.readDB()
	if err != nil {
		return result, err
	}
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	where, args := requestLogListWhere(platform, providerID, rangeKey, costTier, httpStatus)
	if err := tx.QueryRow("SELECT COUNT(*) FROM request_log"+where, args...).Scan(&result.Total); err != nil {
		if isNoSuchTableErr(err) {
			result.Total = 0
			return result, nil
		}
		return result, err
	}
	if result.Total == 0 {
		return result, tx.Commit()
	}

	args = append(args, pageSize, (page-1)*pageSize)
	items, err := q.queryRequestLogs(tx, requestLogPageSQL(where), args...)
	if err != nil {
		if isNoSuchTableErr(err) {
			result.Total = 0
			return result, nil
		}
		return result, err
	}
	result.Items = items
	return result, tx.Commit()
}

// requestLogPageIDsSQL 按 created_at 倒序取当前页 ID：WHERE 以 created_at 范围
// 过滤，排序必须与之同列才能沿索引提前终止；若按 id 排序，SQLite 需要把范围内
// 所有行取出再排序（7 天十几万行时每页数百毫秒）。created_at 是请求结束入队的
// 时刻，与 id 顺序基本一致，同一秒内再以 id 倒序打破平局，保证分页稳定。
func requestLogPageIDsSQL(where string) string {
	return "SELECT id FROM request_log" + where + " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"
}

// requestLogPageSQL 先物化当前页 ID，再按主键读取这些宽行，深分页时不必为跳过的行回表。
func requestLogPageSQL(where string) string {
	return "WITH page_ids AS MATERIALIZED (" + requestLogPageIDsSQL(where) + ") SELECT " + requestLogSelectColumns +
		" FROM request_log WHERE id IN (SELECT id FROM page_ids) ORDER BY created_at DESC, id DESC"
}

func requestLogListWhere(platform string, providerID kernel.ProviderID, rangeKey, costTier, httpStatus string) (string, []any) {
	rangeSpec := buildLogRangeSpec(rangeKey, timeNow())
	where := " WHERE created_at >= ? AND created_at < ?"
	args := []any{rangeSpec.startUTCString(), rangeSpec.endUTCString()}
	if platform != "" {
		where += " AND platform = ?"
		args = append(args, platform)
	}
	if !providerID.IsZero() {
		where += " AND provider_id = ?"
		args = append(args, providerID.String())
	}
	costClause, costArgs := costTierSQLClause(normalizeRequestLogCostTier(costTier))
	where += costClause
	args = append(args, costArgs...)
	statusClause, statusArgs := httpStatusSQLClause(normalizeRequestLogHTTPStatus(httpStatus))
	where += statusClause
	args = append(args, statusArgs...)
	return where, args
}

type requestLogQuerier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func (q *SQLiteQueries) queryRequestLogs(db requestLogQuerier, query string, args ...any) ([]observabilitydomain.RequestLog, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]observabilitydomain.RequestLog, 0)
	for rows.Next() {
		var logEntry observabilitydomain.RequestLog
		if err := rows.Scan(
			&logEntry.ID,
			&logEntry.Platform,
			&logEntry.Model,
			&logEntry.ResponseModel,
			&logEntry.Provider,
			&logEntry.ProviderID,
			&logEntry.SessionID,
			&logEntry.HttpCode,
			&logEntry.InputTokens,
			&logEntry.OutputTokens,
			&logEntry.CacheCreateTokens,
			&logEntry.CacheReadTokens,
			&logEntry.ReasoningTokens,
			&logEntry.CreatedAt,
			&logEntry.IsStream,
			&logEntry.IsFast,
			&logEntry.DurationSec,
			&logEntry.TTFTSec,
			&logEntry.TotalCost,
			&logEntry.HasPricing,
			&logEntry.PricingKind,
			&logEntry.PricingKey,
		); err != nil {
			return nil, err
		}
		// 费用在写入时冻结，这里只按落库值归档，不重算。
		logEntry.CostTier = classifyRequestLogCostTier(logEntry.HasPricing, logEntry.TotalCost)
		logs = append(logs, logEntry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return logs, nil
}

// requestLogProvidersSQL 用递归 CTE 做松散索引扫描：每一步沿索引跳到下一个供应商标识，
// 耗时只与供应商数量有关；SELECT DISTINCT 则要遍历 30 天内的全部索引项。
func requestLogProvidersSQL(platform string) (string, []any) {
	filter := ""
	var args []any
	if platform != "" {
		filter = " AND platform = ?"
		args = []any{platform, platform}
	}
	return "WITH RECURSIVE providers(provider_id) AS (" +
		"SELECT MIN(provider_id) FROM request_log WHERE provider_id > ''" + filter +
		" UNION ALL SELECT (SELECT MIN(provider_id) FROM request_log WHERE provider_id > providers.provider_id" + filter + ")" +
		" FROM providers WHERE providers.provider_id IS NOT NULL)" +
		" SELECT provider_id FROM providers WHERE provider_id IS NOT NULL", args
}

// requestLogLatestProviderSnapshotSQL 取某个标识最近一条日志的平台与名称快照，
// 走 (provider_id, created_at DESC) 索引，每个标识只读一行。
const requestLogLatestProviderSnapshotSQL = `SELECT COALESCE(platform, ''), COALESCE(provider, '')
	FROM request_log WHERE provider_id = ? ORDER BY created_at DESC LIMIT 1`

// ListProviders 返回日志里出现过的供应商（按标识去重）。名称是日志里最近的快照，
// 由 facade 换成当前名称并标记已删除的供应商。
func (q *SQLiteQueries) ListProviders(platform string) ([]observabilitydomain.LogProviderOption, error) {
	db, err := q.readDB()
	if err != nil {
		return nil, err
	}
	query, args := requestLogProvidersSQL(platform)
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	ids := make([]kernel.ProviderID, 0)
	for rows.Next() {
		var id kernel.ProviderID
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	options := make([]observabilitydomain.LogProviderOption, 0, len(ids))
	for _, id := range ids {
		option := observabilitydomain.LogProviderOption{ProviderID: id}
		if err := db.QueryRow(requestLogLatestProviderSnapshotSQL, id.String()).Scan(&option.Platform, &option.Name); err != nil {
			return nil, err
		}
		option.Name = strings.TrimSpace(option.Name)
		options = append(options, option)
	}
	return options, nil
}
