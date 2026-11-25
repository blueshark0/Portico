package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

// AccountUsageProfileSource 复用 routing Service 的深拷贝 Profile 与代理偏好读取。
type AccountUsageProfileSource interface {
	GetProfile(ctx context.Context, platform string) (domain.RouteProfile, error)
	GetAppPreferences(ctx context.Context) (domain.AppPreferences, error)
}

// AccountUsageService 每次显式调用只查询一次，不维护后台任务或跨身份缓存。
type AccountUsageService struct {
	profiles AccountUsageProfileSource
	adapters []domain.AccountUsageAdapter
	now      func() time.Time
}

func NewAccountUsageService(
	profiles AccountUsageProfileSource,
	adapters ...domain.AccountUsageAdapter,
) *AccountUsageService {
	return &AccountUsageService{
		profiles: profiles,
		adapters: adapters,
		now:      time.Now,
	}
}

func (s *AccountUsageService) Query(
	ctx context.Context,
	platform string,
	providerID kernel.ProviderID,
) (domain.AccountUsageResult, error) {
	parsed, err := kernel.ParsePlatform(platform)
	if err != nil {
		return domain.AccountUsageResult{}, err
	}
	profile, err := s.profiles.GetProfile(ctx, parsed.String())
	if err != nil {
		return domain.AccountUsageResult{}, err
	}
	provider := profile.FindProviderByID(providerID)
	if provider == nil {
		return accountUsageFailure(domain.AccountUsageErrorProviderNotFound), nil
	}
	if provider.Archived {
		return accountUsageFailure(domain.AccountUsageErrorUnsupportedProvider), nil
	}

	var adapter domain.AccountUsageAdapter
	for _, candidate := range s.adapters {
		if candidate.Supports(provider.APIURL) {
			adapter = candidate
			break
		}
	}
	if adapter == nil {
		return accountUsageFailure(domain.AccountUsageErrorUnsupportedProvider), nil
	}

	apiKey := strings.TrimSpace(provider.EffectiveAPIKey())
	if apiKey == "" {
		return accountUsageFailure(domain.AccountUsageErrorNoAPIKey), nil
	}
	preferences, err := s.profiles.GetAppPreferences(ctx)
	if err != nil {
		return domain.AccountUsageResult{}, err
	}

	snapshot, err := adapter.Query(ctx, domain.AccountUsageRequest{
		BaseURL:            provider.APIURL,
		APIKey:             apiKey,
		ProxyURL:           provider.ResolveProxyURL(preferences.ProxyEnabled, preferences.ProxyURL),
		InsecureSkipVerify: provider.InsecureSkipVerify,
	})
	if err != nil {
		var usageErr *domain.AccountUsageError
		if errors.As(err, &usageErr) && usageErr.Code != "" {
			return accountUsageFailure(usageErr.Code), nil
		}
		// adapter 的未知错误同样不能泄露上游正文或凭证。
		return accountUsageFailure(domain.AccountUsageErrorQueryFailed), nil
	}

	snapshot.FetchedAt = s.now().UTC().Format(time.RFC3339)
	if snapshot.Ratios == nil {
		snapshot.Ratios = []domain.AccountUsageRatioMetric{}
	}
	if snapshot.Counters == nil {
		snapshot.Counters = []domain.AccountUsageCounterMetric{}
	}
	return domain.AccountUsageResult{Snapshot: &snapshot}, nil
}

func accountUsageFailure(code string) domain.AccountUsageResult {
	return domain.AccountUsageResult{ErrorCode: code}
}
