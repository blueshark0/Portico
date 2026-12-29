package relay

import (
	"context"
	"fmt"

	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

func (s *Server) validateConfig() []string {
	warnings := make([]string, 0)
	for _, platform := range kernel.AllPlatforms() {
		profile, err := s.routingService.GetProfile(context.Background(), platform.String())
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("[%s] 加载配置失败: %v", platform, err))
			continue
		}
		providerCount := 0
		for _, p := range profile.Providers {
			providerCount++
			if errs := p.ValidateConfiguration(); len(errs) > 0 {
				for _, errMsg := range errs {
					warnings = append(warnings, fmt.Sprintf("[%s/%s] %s", platform, p.Name, errMsg))
				}
			}
		}
		if providerCount == 0 {
			warnings = append(warnings, fmt.Sprintf("[%s] 没有配置 provider", platform))
		}
	}
	return warnings
}

// reconcileSessionBindings 在开始接收请求前解除指向已不存在或已归档供应商的会话绑定，
// 收敛"供应商已删除、但进程在通知会话前退出"的窗口与升级迁移遗留的悬空绑定。
// 读不到某个平台的配置时跳过该平台：宁可保留绑定，也不能把有效绑定当成悬空清掉。
func (s *Server) reconcileSessionBindings() {
	if s.sessionService == nil {
		return
	}
	for _, platform := range kernel.AllPlatforms() {
		profile, err := s.routingService.GetProfile(context.Background(), platform.String())
		if err != nil {
			relayWarnf("会话绑定对账跳过 %s：读取配置失败: %v", platform, err)
			continue
		}
		live := make([]kernel.ProviderID, 0, len(profile.Providers))
		for _, provider := range profile.Providers {
			if !provider.Archived {
				live = append(live, provider.ID)
			}
		}
		if err := s.sessionService.ReconcileProviders(platform.String(), live); err != nil {
			relayWarnf("会话绑定对账失败 %s: %v", platform, err)
		}
	}
}

func (s *Server) loadProfile(kind string) (routingdomain.RouteProfile, error) {
	profile, err := s.routingService.GetProfile(context.Background(), kind)
	if err != nil {
		return routingdomain.RouteProfile{}, fmt.Errorf("failed to load providers: %w", err)
	}
	return profile, nil
}

func (s *Server) initProxyConfig() {
	prefs, err := s.routingService.GetAppPreferences(context.Background())
	if err != nil {
		relayWarnf("failed to load proxy preferences: %v", err)
		return
	}
	s.proxyMu.Lock()
	s.proxyEnabled = prefs.ProxyEnabled
	s.proxyURL = prefs.ProxyURL
	s.proxyMu.Unlock()
}

func (s *Server) SetProxyConfig(enabled bool, url string) {
	s.proxyMu.Lock()
	s.proxyEnabled = enabled
	s.proxyURL = url
	s.proxyMu.Unlock()
	s.ResetUpstreamConnections()
}

func (s *Server) getProxyURL() string {
	s.proxyMu.RLock()
	defer s.proxyMu.RUnlock()
	if s.proxyEnabled && s.proxyURL != "" {
		return s.proxyURL
	}
	return ""
}

func (s *Server) getProxyURLForProvider(provider *routingdomain.Provider) string {
	s.proxyMu.RLock()
	enabled := s.proxyEnabled
	globalURL := s.proxyURL
	s.proxyMu.RUnlock()
	proxyURL := provider.ResolveProxyURL(enabled, globalURL)
	if proxyURL != "" {
		relayDebugf("provider %s proxy: %s", provider.Name, proxyURL)
	}
	return proxyURL
}
