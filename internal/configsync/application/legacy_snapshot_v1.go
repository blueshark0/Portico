package application

import (
	"encoding/json"

	configsyncdomain "portico/internal/configsync/domain"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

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

// encoding/json 优先使用浅层同名字段，旧版整数标识和方案列表以外的字段沿用当前定义。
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

// v1 整数标识可能跨设备重号。按平台和名称生成与本地迁移一致的标识，
// 只在同一份平台配置内用旧标识查找默认供应商和方案来源。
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
		// 仅 nil 触发从兼容字段生成默认方案，空切片须保留。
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
