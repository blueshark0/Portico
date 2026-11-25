package wails

import (
	"context"
	"portico/internal/shared/kernel"

	routingapp "portico/internal/routing/application"
	routingdomain "portico/internal/routing/domain"
)

type AccountUsageFacade struct {
	service *routingapp.AccountUsageService
}

func NewAccountUsageFacade(service *routingapp.AccountUsageService) *AccountUsageFacade {
	return &AccountUsageFacade{service: service}
}

// QueryAccountUsage 只由前端显式用户动作调用；service 自身不建立轮询或缓存。
func (f *AccountUsageFacade) QueryAccountUsage(
	platform string,
	providerID kernel.ProviderID,
) (routingdomain.AccountUsageResult, error) {
	return f.service.Query(context.Background(), platform, providerID)
}
