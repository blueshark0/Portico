package wails

import (
	"context"
	"log"

	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

// ProviderDirectory 读取供应商当前配置（routing Service 满足）。会话与请求日志只记
// 稳定标识，展示时按标识取当前名称：改名后各页面立即显示新名称。
type ProviderDirectory interface {
	GetProfile(ctx context.Context, platform string) (routingdomain.RouteProfile, error)
}

// providerCatalog 是一次读取的各平台当前供应商。loaded 记录读取成功的平台：
// 读取失败的平台无法判断某个标识是否已被删除，不能据此标记"已删除"。
type providerCatalog struct {
	names  map[kernel.ProviderID]string
	loaded map[string]bool
}

func loadProviderCatalog(directory ProviderDirectory, platforms ...string) providerCatalog {
	catalog := providerCatalog{names: map[kernel.ProviderID]string{}, loaded: map[string]bool{}}
	if directory == nil {
		return catalog
	}
	if len(platforms) == 0 {
		for _, platform := range kernel.AllPlatforms() {
			platforms = append(platforms, platform.String())
		}
	}
	for _, platform := range platforms {
		if platform == "" || catalog.loaded[platform] {
			continue
		}
		profile, err := directory.GetProfile(context.Background(), platform)
		if err != nil {
			log.Printf("读取供应商配置失败，暂不显示当前名称: platform=%s err=%v", platform, err)
			continue
		}
		catalog.loaded[platform] = true
		for _, provider := range profile.Providers {
			catalog.names[provider.ID] = provider.Name
		}
	}
	return catalog
}

// resolve 返回标识对应的当前名称。exists=false 且 removed=true 表示该平台配置已读取、
// 其中确实没有这个标识；两者都为 false 表示无法判断（配置读取失败）。
func (c providerCatalog) resolve(platform string, id kernel.ProviderID) (name string, exists bool, removed bool) {
	if name, ok := c.names[id]; ok {
		return name, true, false
	}
	return "", false, c.loaded[platform]
}
