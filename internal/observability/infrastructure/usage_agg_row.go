package infrastructure

import (
	"database/sql"
	"log"
)

// usageHasTokensSQL 排除 token 数为 0 的请求（多为失败请求），它们没有费用可言。
const usageHasTokensSQL = `(COALESCE(input_tokens, 0) + COALESCE(output_tokens, 0) + COALESCE(cache_create_tokens, 0) + COALESCE(cache_read_tokens, 0)) > 0`

// usageAggCostColumns 是三条聚合统计共用的费用列：直接累加写入时冻结的 total_cost，
// 并统计未定价 / 估算的请求次数。尚未回填费用的旧行（total_cost 为 NULL）不计入金额，
// 也不算作未定价。
const usageAggCostColumns = `COALESCE(SUM(total_cost), 0) AS total_cost,
	SUM(CASE WHEN has_pricing = 0 AND ` + usageHasTokensSQL + ` THEN 1 ELSE 0 END) AS unpriced_requests,
	SUM(CASE WHEN pricing_kind = 'estimated' AND ` + usageHasTokensSQL + ` THEN 1 ELSE 0 END) AS estimated_requests`

// usageAggRow 是三条聚合统计（HeatmapStats/StatsSince/ProviderDailyStats）
// 共用的行结构：新增维度时只需改这里与各查询的 SELECT 列，
// 不再需要同步三份 Scan。
type usageAggRow struct {
	key            string // 时间 bucket 或供应商标识
	totalRequests  int64
	successfulReqs int64 // 仅 withSuccess 查询填充
	input          int64
	output         int64
	reasoning      int64
	cacheCreate    int64
	cacheRead      int64
	totalCost      float64
	unpriced       int64
	estimated      int64
}

// scanUsageAggRow 按统一列序扫描一行：key, total_requests, [successful_requests,]
// input, output, reasoning, cache_create, cache_read, total_cost, unpriced_requests,
// estimated_requests，查询在这些列之后多选的列依次扫进 extra。
// 返回的 bool 表示该行 key 是否有效（无效行应跳过）。
func scanUsageAggRow(rows *sql.Rows, withSuccess bool, extra ...any) (usageAggRow, bool, error) {
	var key sql.NullString
	var totalRequests, successfulReqs sql.NullInt64
	var input, output, reasoning, cacheCreate, cacheRead, unpriced, estimated sql.NullInt64
	var totalCost sql.NullFloat64

	dest := []any{&key, &totalRequests}
	if withSuccess {
		dest = append(dest, &successfulReqs)
	}
	dest = append(dest, &input, &output, &reasoning, &cacheCreate, &cacheRead, &totalCost, &unpriced, &estimated)
	dest = append(dest, extra...)
	if err := rows.Scan(dest...); err != nil {
		return usageAggRow{}, false, err
	}
	if !key.Valid {
		return usageAggRow{}, false, nil
	}
	return usageAggRow{
		key:            key.String,
		totalRequests:  nullInt64(totalRequests),
		successfulReqs: nullInt64(successfulReqs),
		input:          nullInt64(input),
		output:         nullInt64(output),
		reasoning:      nullInt64(reasoning),
		cacheCreate:    nullInt64(cacheCreate),
		cacheRead:      nullInt64(cacheRead),
		totalCost:      totalCost.Float64,
		unpriced:       nullInt64(unpriced),
		estimated:      nullInt64(estimated),
	}, true, nil
}

// warnSkippedStatRows 汇总提示被丢弃的脏行：静默 continue 会让统计悄悄偏少。
func warnSkippedStatRows(queryName string, skipped int) {
	if skipped > 0 {
		log.Printf("[WARN] [observability] %s 丢弃了 %d 行无法解析时间的统计数据\n", queryName, skipped)
	}
}
