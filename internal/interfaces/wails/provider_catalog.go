package wails

import (
	"context"
	"log"

	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

// ProviderDirectory 供会话和日志按标识查询供应商当前名称。
type ProviderDirectory interface {
	GetProfile(ctx context.Context, platform string) (routingdomain.RouteProfile, error)
}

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

// 只有成功加载平台配置后才能判定供应商已删除。两个标志均为 false 表示状态未知。
func (c providerCatalog) resolve(platform string, id kernel.ProviderID) (name string, exists bool, removed bool) {
	if name, ok := c.names[id]; ok {
		return name, true, false
	}
	return "", false, c.loaded[platform]
}
