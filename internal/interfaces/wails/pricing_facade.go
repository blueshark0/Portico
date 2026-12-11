package wails

import (
	"context"
	"strings"

	observabilityapp "portico/internal/observability/application"
	observabilitydomain "portico/internal/observability/domain"
	routingdomain "portico/internal/routing/domain"
)

// AppPreferencesSource 读取应用偏好，更新价格表时沿用设置里的全局代理。
type AppPreferencesSource interface {
	GetAppPreferences(ctx context.Context) (routingdomain.AppPreferences, error)
}

// PricingFacade 暴露模型价格相关的操作：自定义价格、待补价模型列表与价格表查询。
// 价格变化只影响之后写入的请求，已有记录保持写入时的金额。
type PricingFacade struct {
	service     *observabilityapp.PricingService
	preferences AppPreferencesSource
}

func NewPricingFacade(service *observabilityapp.PricingService, preferences AppPreferencesSource) *PricingFacade {
	return &PricingFacade{service: service, preferences: preferences}
}

func (f *PricingFacade) GetPricingInfo() observabilitydomain.PricingTableInfo {
	return f.service.TableInfo()
}

func (f *PricingFacade) ListCustomPrices() ([]observabilitydomain.CustomPrice, error) {
	return f.service.ListCustomPrices(context.Background())
}

func (f *PricingFacade) SaveCustomPrice(price observabilitydomain.CustomPrice) (observabilitydomain.CustomPrice, error) {
	return f.service.SaveCustomPrice(context.Background(), price)
}

func (f *PricingFacade) DeleteCustomPrice(model string) error {
	return f.service.DeleteCustomPrice(context.Background(), model)
}

// ListPricingAttentionModels 返回近 days 天写入时未定价或估算的模型。
func (f *PricingFacade) ListPricingAttentionModels(days int) ([]observabilitydomain.PricingAttentionModel, error) {
	return f.service.ListAttentionModels(days)
}

// SearchPricingModels 在价格表里查找可参照的条目，供「设置模型价格」预填数值。
func (f *PricingFacade) SearchPricingModels(query string, limit int) []observabilitydomain.PricingCandidate {
	return f.service.SearchModels(query, limit)
}

// RefreshPricingTable 从 LiteLLM 下载最新价格表并立即生效（只影响之后的新请求）。
// 失败时保留原价格表，结果里的 code 说明原因。
func (f *PricingFacade) RefreshPricingTable() observabilitydomain.PricingRefreshResult {
	ctx := context.Background()
	proxyURL := ""
	if f.preferences != nil {
		if prefs, err := f.preferences.GetAppPreferences(ctx); err == nil && prefs.ProxyEnabled {
			proxyURL = strings.TrimSpace(prefs.ProxyURL)
		}
	}
	return f.service.RefreshTable(ctx, proxyURL)
}
