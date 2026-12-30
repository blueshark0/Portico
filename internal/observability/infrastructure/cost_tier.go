package infrastructure

import "strings"

const (
	requestLogCostTierAll    = "all"
	requestLogCostTierLow    = "low"
	requestLogCostTierMedium = "medium"
	requestLogCostTierHigh   = "high"

	// 筛选与前端着色共用这组美元阈值，两个边界值都归入中档。
	costTierLowMax    = 0.1
	costTierMediumMax = 0.5

	defaultRequestLogPageSize = 15
)

func normalizeRequestLogPagination(page int, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	switch pageSize {
	case 15, 30, 50, 100, 200:
	default:
		pageSize = defaultRequestLogPageSize
	}
	return page, pageSize
}

func normalizeRequestLogCostTier(costTier string) string {
	switch strings.ToLower(strings.TrimSpace(costTier)) {
	case requestLogCostTierLow:
		return requestLogCostTierLow
	case requestLogCostTierMedium:
		return requestLogCostTierMedium
	case requestLogCostTierHigh:
		return requestLogCostTierHigh
	default:
		return requestLogCostTierAll
	}
}

func classifyRequestLogCostTier(hasPricing bool, totalCost float64) string {
	if !hasPricing {
		return ""
	}
	switch {
	case totalCost < costTierLowMax:
		return requestLogCostTierLow
	case totalCost > costTierMediumMax:
		return requestLogCostTierHigh
	default:
		return requestLogCostTierMedium
	}
}

// 档位筛选沿用写入时的费用，排除未定价和待回填的请求。
func costTierSQLClause(costTier string) (string, []any) {
	switch costTier {
	case requestLogCostTierLow:
		return " AND has_pricing = 1 AND total_cost < ?", []any{costTierLowMax}
	case requestLogCostTierMedium:
		return " AND has_pricing = 1 AND total_cost >= ? AND total_cost <= ?", []any{costTierLowMax, costTierMediumMax}
	case requestLogCostTierHigh:
		return " AND has_pricing = 1 AND total_cost > ?", []any{costTierMediumMax}
	default:
		return "", nil
	}
}
