package wails

import (
	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/kernel"
)

// ObservabilityQueries 按稳定标识筛选和分组，日志中的供应商名称仅作历史快照。
type ObservabilityQueries interface {
	ListRequestLogs(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string, page int, pageSize int) (observabilitydomain.RequestLogPage, error)
	ExportRequestLogs(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string) ([]observabilitydomain.RequestLog, error)
	ListSessionRequestLogs(platform string, sessionID string) ([]observabilitydomain.RequestLog, error)
	ListProviders(platform string) ([]observabilitydomain.LogProviderOption, error)
	StatsSince(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string) (observabilitydomain.LogStats, error)
	ProviderDailyStats(platform string) ([]observabilitydomain.ProviderDailyStat, error)
	HeatmapStats(days int) ([]observabilitydomain.HeatmapStat, error)
}

// ObservabilityFacade 在查询结果上把名称快照换成供应商的当前名称：
// 供应商改名后，历史日志与筛选项立即显示新名称；已删除的供应商保留快照。
type ObservabilityFacade struct {
	queries   ObservabilityQueries
	providers ProviderDirectory
}

func NewObservabilityFacade(queries ObservabilityQueries, providers ProviderDirectory) *ObservabilityFacade {
	return &ObservabilityFacade{queries: queries, providers: providers}
}

func (f *ObservabilityFacade) ListRequestLogs(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string, page int, pageSize int) (observabilitydomain.RequestLogPage, error) {
	result, err := f.queries.ListRequestLogs(platform, providerID, rangeKey, costTier, httpStatus, page, pageSize)
	if err != nil {
		return result, err
	}
	f.applyCurrentNames(result.Items, platform)
	return result, nil
}

func (f *ObservabilityFacade) ExportRequestLogs(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string) ([]observabilitydomain.RequestLog, error) {
	logs, err := f.queries.ExportRequestLogs(platform, providerID, rangeKey, costTier, httpStatus)
	if err != nil {
		return nil, err
	}
	f.applyCurrentNames(logs, platform)
	return logs, nil
}

func (f *ObservabilityFacade) ListSessionRequestLogs(platform string, sessionID string) ([]observabilitydomain.RequestLog, error) {
	logs, err := f.queries.ListSessionRequestLogs(platform, sessionID)
	if err != nil {
		return nil, err
	}
	f.applyCurrentNames(logs, platform)
	return logs, nil
}

func (f *ObservabilityFacade) ListProviders(platform string) ([]observabilitydomain.LogProviderOption, error) {
	options, err := f.queries.ListProviders(platform)
	if err != nil {
		return nil, err
	}
	catalog := f.catalogFor(platform)
	for idx := range options {
		option := &options[idx]
		name, exists, removed := catalog.resolve(option.Platform, option.ProviderID)
		if exists {
			option.Name = name
		}
		option.Removed = removed
	}
	return options, nil
}

func (f *ObservabilityFacade) StatsSince(platform string, providerID kernel.ProviderID, rangeKey string, costTier string, httpStatus string) (observabilitydomain.LogStats, error) {
	return f.queries.StatsSince(platform, providerID, rangeKey, costTier, httpStatus)
}

func (f *ObservabilityFacade) ProviderDailyStats(platform string) ([]observabilitydomain.ProviderDailyStat, error) {
	stats, err := f.queries.ProviderDailyStats(platform)
	if err != nil {
		return nil, err
	}
	catalog := f.catalogFor(platform)
	for idx := range stats {
		if name, exists, _ := catalog.resolve(platform, stats[idx].ProviderID); exists {
			stats[idx].Provider = name
		}
	}
	return stats, nil
}

func (f *ObservabilityFacade) HeatmapStats(days int) ([]observabilitydomain.HeatmapStat, error) {
	return f.queries.HeatmapStats(days)
}

func (f *ObservabilityFacade) catalogFor(platform string) providerCatalog {
	if platform == "" {
		return loadProviderCatalog(f.providers)
	}
	return loadProviderCatalog(f.providers, platform)
}

func (f *ObservabilityFacade) applyCurrentNames(logs []observabilitydomain.RequestLog, platform string) {
	if len(logs) == 0 {
		return
	}
	catalog := f.catalogFor(platform)
	for idx := range logs {
		if name, exists, _ := catalog.resolve(logs[idx].Platform, logs[idx].ProviderID); exists {
			logs[idx].Provider = name
		}
	}
}
