package infrastructure

import (
	"database/sql"
	"log"
)

// 未定价和估算次数只统计有计费用量的请求。
const usageHasTokensSQL = `(COALESCE(input_tokens, 0) + COALESCE(output_tokens, 0) + COALESCE(cache_create_tokens, 0) + COALESCE(cache_read_tokens, 0)) > 0`

// 费用尚未回填的记录不计入金额，也不算作未定价。
const usageAggCostColumns = `COALESCE(SUM(total_cost), 0) AS total_cost,
	SUM(CASE WHEN has_pricing = 0 AND ` + usageHasTokensSQL + ` THEN 1 ELSE 0 END) AS unpriced_requests,
	SUM(CASE WHEN pricing_kind = 'estimated' AND ` + usageHasTokensSQL + ` THEN 1 ELSE 0 END) AS estimated_requests`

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

// 聚合查询须与扫描顺序一致。成功数可选，附加列按顺序传入 extra。
// 分组键为 NULL 时返回 false，调用方应跳过该行。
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

func warnSkippedStatRows(queryName string, skipped int) {
	if skipped > 0 {
		log.Printf("[WARN] [observability] %s 丢弃了 %d 行无法解析时间的统计数据\n", queryName, skipped)
	}
}
