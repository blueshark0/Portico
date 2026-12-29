package infrastructure

import (
	"database/sql"
	"time"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

const statsCacheTTL = 5 * time.Minute

// SQLiteQueries 只读落库的费用列：费用在写入时按当时的价格冻结，查询不再重算。
type SQLiteQueries struct {
	dbName string

	statsCache         *ttlCache[observabilitydomain.LogStats]
	providerDailyCache *ttlCache[[]observabilitydomain.ProviderDailyStat]
	heatmapCache       *ttlCache[[]observabilitydomain.HeatmapStat]
}

func NewSQLiteQueries() *SQLiteQueries {
	return &SQLiteQueries{
		// 日志写入会使区间统计缓存立即失效。TTL 长于界面刷新间隔，可避免无变化时反复聚合。
		statsCache:         newVersionedTTLCache(statsCacheTTL, cloneLogStats, currentRequestLogDataVersion),
		providerDailyCache: newTTLCache(5*time.Minute, cloneProviderDailyStats),
		heatmapCache:       newTTLCache(5*time.Minute, cloneHeatmapStats),
	}
}

func (q *SQLiteQueries) readDB() (*sql.DB, error) {
	if q.dbName != "" {
		return storage.DB(q.dbName)
	}
	return requestLogReadDB()
}

func decorateRequestLogCost(pricing *modelpricing.Service, logEntry *observabilitydomain.RequestLog) {
	if pricing == nil || logEntry == nil {
		return
	}
	usage := modelpricing.UsageSnapshot{
		InputTokens:       logEntry.InputTokens,
		OutputTokens:      logEntry.OutputTokens,
		CacheCreateTokens: logEntry.CacheCreateTokens,
		CacheReadTokens:   logEntry.CacheReadTokens,
		IsFast:            logEntry.IsFast,
	}
	cost := pricing.CalculateCost(logEntry.Model, usage)
	logEntry.TotalCost = cost.TotalCost
	logEntry.HasPricing = cost.HasPricing
	logEntry.PricingKind = string(cost.MatchKind)
	logEntry.PricingKey = cost.MatchedKey
	logEntry.CostTier = classifyRequestLogCostTier(cost.HasPricing, cost.TotalCost)
}

func cloneLogStats(stats observabilitydomain.LogStats) observabilitydomain.LogStats {
	cloned := stats
	if stats.Series == nil {
		cloned.Series = []observabilitydomain.LogStatsSeries{}
		return cloned
	}
	cloned.Series = append([]observabilitydomain.LogStatsSeries(nil), stats.Series...)
	return cloned
}

func cloneProviderDailyStats(stats []observabilitydomain.ProviderDailyStat) []observabilitydomain.ProviderDailyStat {
	if stats == nil {
		return []observabilitydomain.ProviderDailyStat{}
	}
	return append([]observabilitydomain.ProviderDailyStat(nil), stats...)
}

func cloneHeatmapStats(stats []observabilitydomain.HeatmapStat) []observabilitydomain.HeatmapStat {
	if stats == nil {
		return []observabilitydomain.HeatmapStat{}
	}
	return append([]observabilitydomain.HeatmapStat(nil), stats...)
}
