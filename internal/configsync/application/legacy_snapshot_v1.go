package application

import (
	"encoding/json"

	configsyncdomain "portico/internal/configsync/domain"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

// v1 快照（v1.0.0 写入）的供应商标识是前端按 max+1 生成的整数，不同设备上同一个
// 整数可能指向不同供应商，不能直接采用。这里按 kernel.LegacyProviderID(平台, 名称)
// 换算，与本地库迁移得到同一标识；默认供应商与方案来源在同一 profile 内按旧整数翻译。
//
// 解码结构内嵌当前领域结构，只用同名的浅层字段遮蔽 id、defaultProviderId 与方案列表：
// encoding/json 取层级更浅的字段，其余字段原样沿用当前定义。

type snapshotV1 struct {
	Backend backendSnapshotV1              `json:"backend"`
	UI      configsyncdomain.UIPreferences `json:"ui"`
}

type backendSnapshotV1 struct {
	AppPreferences routingdomain.AppPreferences `json:"appPreferences"`
	ClaudeProfile  routeProfileV1               `json:"claudeProfile"`
	CodexProfile   routeProfileV1               `json:"codexProfile"`
	GeminiProfile  routeProfileV1               `json:"geminiProfile"`
}

type routeProfileV1 struct {
	Platform          kernel.Platform `json:"platform"`
	DefaultProviderID *int            `json:"defaultProviderId"`
	Providers         []providerV1    `json:"providers"`
}

type providerV1 struct {
	routingdomain.Provider
	ID                  int                    `json:"id"`
	ModelMappingSchemes []modelMappingSchemeV1 `json:"modelMappingSchemes,omitempty"`
}

type modelMappingSchemeV1 struct {
	routingdomain.ModelMappingScheme
	CopiedFromProviderID int `json:"copiedFromProviderId,omitempty"`
}

func decodeSnapshotV1(plaintext []byte) (configsyncdomain.ConfigSnapshot, error) {
	var legacy snapshotV1
	if err := json.Unmarshal(plaintext, &legacy); err != nil {
		return configsyncdomain.ConfigSnapshot{}, err
	}
	return configsyncdomain.ConfigSnapshot{
		Backend: configsyncdomain.BackendSnapshot{
			AppPreferences: legacy.Backend.AppPreferences,
			ClaudeProfile:  legacy.Backend.ClaudeProfile.toCurrent(),
			CodexProfile:   legacy.Backend.CodexProfile.toCurrent(),
			GeminiProfile:  legacy.Backend.GeminiProfile.toCurrent(),
		},
		UI: legacy.UI,
	}, nil
}

func (p routeProfileV1) toCurrent() routingdomain.RouteProfile {
	newIDs := make(map[int]kernel.ProviderID, len(p.Providers))
	for _, legacy := range p.Providers {
		newIDs[legacy.ID] = kernel.LegacyProviderID(p.Platform, legacy.Name)
	}

	profile := routingdomain.RouteProfile{
		Platform:  p.Platform,
		Providers: make([]routingdomain.Provider, 0, len(p.Providers)),
	}
	if p.DefaultProviderID != nil {
		// 默认指向快照内不存在的整数时不设默认，与本地库迁移的处理一致。
		if id, ok := newIDs[*p.DefaultProviderID]; ok {
			profile.DefaultProviderID = &id
		}
	}
	for _, legacy := range p.Providers {
		provider := legacy.Provider
		provider.ID = kernel.LegacyProviderID(p.Platform, legacy.Name)
		// nil 与空切片语义不同（nil 表示需要从兼容字段生成默认方案），必须原样保留。
		provider.ModelMappingSchemes = nil
		if legacy.ModelMappingSchemes != nil {
			provider.ModelMappingSchemes = make([]routingdomain.ModelMappingScheme, 0, len(legacy.ModelMappingSchemes))
			for _, legacyScheme := range legacy.ModelMappingSchemes {
				scheme := legacyScheme.ModelMappingScheme
				scheme.CopiedFromProviderID = ""
				if legacyScheme.CopiedFromProviderID != 0 {
					// 来源已不在快照里时去掉标识，保留展示用的来源名称。
					scheme.CopiedFromProviderID = newIDs[legacyScheme.CopiedFromProviderID]
				}
				provider.ModelMappingSchemes = append(provider.ModelMappingSchemes, scheme)
			}
		}
		profile.Providers = append(profile.Providers, provider)
	}
	return profile
}
