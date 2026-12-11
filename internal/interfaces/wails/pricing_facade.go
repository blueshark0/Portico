package wails

import (
	"context"

	observabilityapp "portico/internal/observability/application"
	observabilitydomain "portico/internal/observability/domain"
)

// PricingFacade 暴露模型价格相关的操作：自定义价格、待补价模型列表与价格表查询。
// 价格变化只影响之后写入的请求，已有记录保持写入时的金额。
type PricingFacade struct {
	service *observabilityapp.PricingService
}

func NewPricingFacade(service *observabilityapp.PricingService) *PricingFacade {
	return &PricingFacade{service: service}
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
