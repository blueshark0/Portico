package domain

import (
	"strings"
	"testing"
	"time"

	"portico/internal/shared/kernel"
)

func TestRouteProfileValidateRejectsDuplicateProviderNames(t *testing.T) {
	profile := RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []Provider{
			{ID: "p1", Name: "Alpha", Position: 1, APIURL: "https://alpha.example", APIKey: "secret"},
			{ID: "p2", Name: " alpha ", Position: 2, APIURL: "https://beta.example", APIKey: "secret"},
		},
	}

	err := profile.Normalize().Validate()
	if err == nil {
		t.Fatal("expected duplicate provider name validation error")
	}
	if !strings.Contains(err.Error(), "duplicate provider name") {
		t.Fatalf("expected duplicate provider name error, got %v", err)
	}
}

func idPtr(value kernel.ProviderID) *kernel.ProviderID {
	return &value
}

func TestRouteProfileValidateArchivedDefault(t *testing.T) {
	profile := RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []Provider{
			{ID: "p1", Name: "Alpha", Position: 1, APIURL: "https://alpha.example", APIKey: "secret", Archived: true},
			{ID: "p2", Name: "Beta", Position: 2, APIURL: "https://beta.example", APIKey: "secret"},
		},
	}

	err := profile.Normalize().Validate()
	if err == nil {
		t.Fatal("expected archived default provider validation error")
	}
	if !strings.Contains(err.Error(), "已归档") {
		t.Fatalf("expected archived default provider error, got %v", err)
	}
}

func TestRouteProfileValidateAllowsArchivedNonDefault(t *testing.T) {
	profile := RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []Provider{
			{ID: "p1", Name: "Alpha", Position: 1, APIURL: "https://alpha.example", APIKey: "secret"},
			{ID: "p2", Name: "Beta", Position: 2, APIURL: "https://beta.example", APIKey: "secret", Archived: true},
		},
	}

	if err := profile.Normalize().Validate(); err != nil {
		t.Fatalf("archived non-default provider should validate, got %v", err)
	}
}

func TestRouteProfileNormalizeClearsArchivedAtWhenRestored(t *testing.T) {
	archivedAt := time.Date(2026, 10, 22, 14, 32, 0, 0, time.FixedZone("test", 8*60*60))
	profile := RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []Provider{{
			ID: "p1", Name: "Alpha", Position: 1, APIURL: "https://alpha.example",
			ArchivedAt: &archivedAt,
		}},
	}

	normalized := profile.Normalize()
	if normalized.Providers[0].ArchivedAt != nil {
		t.Fatalf("expected active provider timestamp to be cleared, got %v", normalized.Providers[0].ArchivedAt)
	}

	profile.Providers[0].Archived = true
	normalized = profile.Normalize()
	if normalized.Providers[0].ArchivedAt == nil {
		t.Fatal("expected archived timestamp to be preserved")
	}
	if normalized.Providers[0].ArchivedAt.Location() != time.UTC {
		t.Fatalf("expected archived timestamp in UTC, got %v", normalized.Providers[0].ArchivedAt.Location())
	}
	normalized.Providers[0].ArchivedAt = nil
	if profile.Providers[0].ArchivedAt == nil {
		t.Fatal("expected normalize to clone archived timestamp pointer")
	}
}

func TestMatchWildcard(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		text    string
		want    bool
	}{
		{name: "exact match without wildcard", pattern: "claude-sonnet-4", text: "claude-sonnet-4", want: true},
		{name: "exact mismatch without wildcard", pattern: "claude-sonnet-4", text: "claude-opus-4", want: false},
		{name: "prefix wildcard hit", pattern: "claude-*", text: "claude-sonnet-4", want: true},
		{name: "prefix wildcard miss", pattern: "claude-*", text: "gpt-4", want: false},
		{name: "suffix wildcard hit", pattern: "*-sonnet", text: "claude-sonnet", want: true},
		{name: "prefix and suffix wildcard hit", pattern: "claude-*-v2", text: "claude-sonnet-v2", want: true},
		{name: "prefix and suffix wildcard miss", pattern: "claude-*-v2", text: "claude-sonnet-v3", want: false},
		{name: "bare wildcard matches everything", pattern: "*", text: "anything", want: true},
		{name: "multiple wildcards are unsupported", pattern: "*sonnet*", text: "claude-sonnet-4", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchWildcard(tt.pattern, tt.text); got != tt.want {
				t.Fatalf("matchWildcard(%q, %q) = %v, want %v", tt.pattern, tt.text, got, tt.want)
			}
		})
	}
}

func TestIsModelSupported(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
		model    string
		want     bool
	}{
		{
			name:     "empty whitelist and mapping accept everything",
			provider: Provider{},
			model:    "any-model",
			want:     true,
		},
		{
			name:     "exact whitelist hit",
			provider: Provider{SupportedModels: map[string]bool{"claude-sonnet-4": true}},
			model:    "claude-sonnet-4",
			want:     true,
		},
		{
			name:     "whitelist wildcard hit",
			provider: Provider{SupportedModels: map[string]bool{"claude-*": true}},
			model:    "claude-opus-4",
			want:     true,
		},
		{
			name:     "explicitly disabled model is not supported",
			provider: Provider{SupportedModels: map[string]bool{"claude-sonnet-4": false}},
			model:    "claude-sonnet-4",
			want:     false,
		},
		{
			name:     "disabled wildcard does not match",
			provider: Provider{SupportedModels: map[string]bool{"claude-*": false}},
			model:    "claude-sonnet-4",
			want:     false,
		},
		{
			name:     "mapping key counts as supported",
			provider: Provider{ModelMapping: map[string]string{"claude-sonnet-4": "vendor/sonnet"}},
			model:    "claude-sonnet-4",
			want:     true,
		},
		{
			name:     "mapping wildcard counts as supported",
			provider: Provider{ModelMapping: map[string]string{"claude-*": "vendor/*"}},
			model:    "claude-sonnet-4",
			want:     true,
		},
		{
			name:     "no hit anywhere",
			provider: Provider{SupportedModels: map[string]bool{"gpt-4": true}, ModelMapping: map[string]string{"gemini-*": "g/*"}},
			model:    "claude-sonnet-4",
			want:     false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.provider.IsModelSupported(tt.model); got != tt.want {
				t.Fatalf("IsModelSupported(%q) = %v, want %v", tt.model, got, tt.want)
			}
		})
	}
}

func TestGetEffectiveModel(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
		model    string
		want     string
	}{
		{
			name:     "no mapping passes through",
			provider: Provider{},
			model:    "claude-sonnet-4",
			want:     "claude-sonnet-4",
		},
		{
			name:     "exact mapping wins over wildcard",
			provider: Provider{ModelMapping: map[string]string{"claude-sonnet-4": "exact-target", "claude-*": "wild/*"}},
			model:    "claude-sonnet-4",
			want:     "exact-target",
		},
		{
			name:     "wildcard mapping expands captured segment",
			provider: Provider{ModelMapping: map[string]string{"claude-*": "anthropic/claude-*"}},
			model:    "claude-sonnet-4.5",
			want:     "anthropic/claude-sonnet-4.5",
		},
		{
			name:     "wildcard mapping to literal replacement",
			provider: Provider{ModelMapping: map[string]string{"claude-*": "fixed-model"}},
			model:    "claude-opus-4",
			want:     "fixed-model",
		},
		{
			name:     "unmatched request passes through",
			provider: Provider{ModelMapping: map[string]string{"gpt-*": "openai/*"}},
			model:    "claude-sonnet-4",
			want:     "claude-sonnet-4",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.provider.GetEffectiveModel(tt.model); got != tt.want {
				t.Fatalf("GetEffectiveModel(%q) = %q, want %q", tt.model, got, tt.want)
			}
		})
	}
}

func TestGetEffectiveModelPrefersMostSpecificWildcardDeterministically(t *testing.T) {
	provider := Provider{ModelMapping: map[string]string{
		"claude-*":        "generic/*",
		"claude-sonnet-*": "sonnet/*",
	}}
	// 重复匹配以检测结果是否依赖 map 遍历顺序。
	for i := 0; i < 100; i++ {
		if got := provider.GetEffectiveModel("claude-sonnet-4.5"); got != "sonnet/4.5" {
			t.Fatalf("iteration %d: GetEffectiveModel = %q, want %q", i, got, "sonnet/4.5")
		}
		if got := provider.GetEffectiveModel("claude-opus-4"); got != "generic/opus-4" {
			t.Fatalf("iteration %d: GetEffectiveModel = %q, want %q", i, got, "generic/opus-4")
		}
	}
}

func TestNormalizeRequestBodyReplacements(t *testing.T) {
	normalized := normalizeRequestBodyReplacements([]RequestBodyReplacement{
		{Path: " model ", Value: ` "vendor/model" `},
		{Path: "metadata.tier", MatchValue: ` "pro" `, Value: `"enterprise"`},
		{Path: "   ", Value: `"dropped"`},
		{Path: "temperature", Value: "   "},
	})

	if len(normalized) != 2 {
		t.Fatalf("expected 2 normalized replacements, got %d: %+v", len(normalized), normalized)
	}
	if normalized[0].Path != "model" || normalized[0].MatchValue != "" || normalized[0].Value != `"vendor/model"` {
		t.Fatalf("expected override entry with trimmed fields, got %+v", normalized[0])
	}
	if normalized[1].Path != "metadata.tier" || normalized[1].MatchValue != `"pro"` || normalized[1].Value != `"enterprise"` {
		t.Fatalf("expected conditional entry with trimmed match value, got %+v", normalized[1])
	}
}

func TestRouteProfileNormalizeMigratesLegacyMappingToDefaultScheme(t *testing.T) {
	legacy := map[string]string{"claude-*": "vendor/claude-*"}
	profile := RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []Provider{{
			ID: "p1", Name: "Alpha", Position: 1,
			ModelMapping: legacy,
		}},
	}

	normalized := profile.Normalize()
	provider := normalized.Providers[0]
	if len(provider.ModelMappingSchemes) != 1 {
		t.Fatalf("expected one migrated scheme, got %+v", provider.ModelMappingSchemes)
	}
	scheme := provider.ModelMappingSchemes[0]
	if scheme.Name != DefaultModelMappingSchemeName || provider.ActiveModelMappingScheme != DefaultModelMappingSchemeName {
		t.Fatalf("expected active default scheme, got %+v", provider)
	}
	if got := provider.GetEffectiveModel("claude-sonnet-4-5"); got != "vendor/claude-sonnet-4-5" {
		t.Fatalf("legacy wildcard mapping changed: %q", got)
	}

	scheme.Mapping["claude-*"] = "mutated/*"
	if legacy["claude-*"] != "vendor/claude-*" {
		t.Fatal("expected scheme mapping to be a deep copy")
	}
}

func TestRouteProfileNormalizeMirrorsOnlyActiveScheme(t *testing.T) {
	profile := RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []Provider{{
			ID: "p1", Name: "Alpha", Position: 1,
			SupportedModels: map[string]bool{"gpt-5": true},
			ModelMappingSchemes: []ModelMappingScheme{
				{Name: "Daily", Mapping: map[string]string{"claude-sonnet-4-5": "vendor/sonnet"}},
				{Name: "Reasoning", Mapping: map[string]string{"claude-sonnet-4-5": "vendor/opus"}},
			},
			ActiveModelMappingScheme: "Reasoning",
		}},
	}

	normalized := profile.Normalize()
	provider := normalized.Providers[0]
	if got := provider.GetEffectiveModel("claude-sonnet-4-5"); got != "vendor/opus" {
		t.Fatalf("expected active scheme mapping, got %q", got)
	}
	if !provider.IsModelSupported("claude-sonnet-4-5") {
		t.Fatal("active mapping key should be supported")
	}

	provider.ActiveModelMappingScheme = ""
	provider.ModelMapping = map[string]string{"stale": "stale-target"}
	deactivated := RouteProfile{Platform: profile.Platform, Providers: []Provider{provider}}.Normalize().Providers[0]
	if got := deactivated.GetEffectiveModel("claude-sonnet-4-5"); got != "claude-sonnet-4-5" {
		t.Fatalf("deactivated scheme must pass through, got %q", got)
	}
	if len(deactivated.ModelMapping) != 0 {
		t.Fatalf("deactivated scheme must clear compatibility mirror, got %+v", deactivated.ModelMapping)
	}
	if deactivated.IsModelSupported("claude-sonnet-4-5") {
		t.Fatal("inactive scheme must not make a request model supported")
	}
}

func TestRouteProfileNormalizeDoesNotResurrectExplicitlyEmptySchemes(t *testing.T) {
	profile := RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []Provider{{
			ID: "p1", Name: "Alpha", Position: 1,
			ModelMapping:        map[string]string{"claude-*": "legacy/*"},
			ModelMappingSchemes: []ModelMappingScheme{},
		}},
	}

	provider := profile.Normalize().Providers[0]
	if len(provider.ModelMappingSchemes) != 0 || len(provider.ModelMapping) != 0 {
		t.Fatalf("explicitly empty schemes must stay empty, got %+v", provider)
	}
}

func TestRouteProfileValidateRejectsInvalidMappingSchemes(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
		want     string
	}{
		{
			name: "empty scheme name",
			provider: Provider{ID: "p1", Name: "Alpha", Position: 1, ModelMappingSchemes: []ModelMappingScheme{
				{Name: " ", Mapping: map[string]string{}},
			}},
			want: "名称不能为空",
		},
		{
			name: "case insensitive duplicate name",
			provider: Provider{ID: "p1", Name: "Alpha", Position: 1, ModelMappingSchemes: []ModelMappingScheme{
				{Name: "Daily", Mapping: map[string]string{}},
				{Name: "daily", Mapping: map[string]string{}},
			}},
			want: "名称重复",
		},
		{
			name: "empty rule model",
			provider: Provider{ID: "p1", Name: "Alpha", Position: 1, ModelMappingSchemes: []ModelMappingScheme{
				{Name: "Daily", Mapping: map[string]string{" ": "target"}},
			}},
			want: "空模型",
		},
		{
			name: "dangling active scheme",
			provider: Provider{ID: "p1", Name: "Alpha", Position: 1,
				ModelMappingSchemes:      []ModelMappingScheme{{Name: "Daily", Mapping: map[string]string{}}},
				ActiveModelMappingScheme: "Missing",
			},
			want: "当前模型映射方案不存在",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := RouteProfile{Platform: kernel.PlatformClaude, Providers: []Provider{tt.provider}}
			err := profile.Normalize().Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}
}

func TestProviderEffectiveAPIKey(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
		want     string
	}{
		{name: "legacy mirror", provider: Provider{APIKey: "legacy-secret"}, want: "legacy-secret"},
		{name: "selected collection entry", provider: Provider{
			APIKey: "stale", ActiveAPIKeyID: "second",
			APIKeys: []ProviderAPIKey{{ID: "first", Value: "one"}, {ID: "second", Value: "two"}},
		}, want: "two"},
		{name: "blank active id uses first", provider: Provider{
			APIKey: "stale", APIKeys: []ProviderAPIKey{{ID: "first", Value: "one"}, {ID: "second", Value: "two"}},
		}, want: "one"},
		{name: "missing active id does not fall back", provider: Provider{
			APIKey: "stale", ActiveAPIKeyID: "missing", APIKeys: []ProviderAPIKey{{ID: "first", Value: "one"}},
		}, want: ""},
		{name: "explicit empty collection never uses legacy mirror", provider: Provider{
			APIKey: "stale", APIKeys: []ProviderAPIKey{},
		}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.provider.EffectiveAPIKey(); got != tt.want {
				t.Fatalf("EffectiveAPIKey() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRouteProfileNormalizeAPIKeys(t *testing.T) {
	legacy := RouteProfile{Platform: kernel.PlatformClaude, Providers: []Provider{{
		ID: "p1", Name: "Alpha", Position: 1, APIKey: "  legacy-secret  ",
	}}}.Normalize().Providers[0]
	if len(legacy.APIKeys) != 1 || legacy.APIKeys[0].ID != "legacy" || legacy.APIKeys[0].Value != "legacy-secret" ||
		legacy.ActiveAPIKeyID != "legacy" || legacy.APIKey != "legacy-secret" {
		t.Fatalf("legacy API key was not normalized: %+v", legacy)
	}

	original := []ProviderAPIKey{
		{ID: " first ", Value: " one ", Note: " daily "},
		{ID: " second ", Value: " two ", Note: " backup "},
	}
	profile := RouteProfile{Platform: kernel.PlatformClaude, Providers: []Provider{{
		ID: "p1", Name: "Alpha", Position: 1, APIKey: "stale", APIKeys: original, ActiveAPIKeyID: " second ",
	}}}
	provider := profile.Normalize().Providers[0]
	if provider.ActiveAPIKeyID != "second" || provider.APIKey != "two" || provider.EffectiveAPIKey() != "two" {
		t.Fatalf("active API key was not mirrored: %+v", provider)
	}
	if provider.APIKeys[0].ID != "first" || provider.APIKeys[0].Value != "one" || provider.APIKeys[0].Note != "daily" {
		t.Fatalf("API key fields were not trimmed: %+v", provider.APIKeys[0])
	}
	provider.APIKeys[0].Value = "mutated"
	provider.APIKeys[0].Note = "mutated"
	if original[0].Value != " one " || original[0].Note != " daily " {
		t.Fatalf("Normalize must deep-copy API keys: %+v", original[0])
	}

	profile.Providers[0].ActiveAPIKeyID = ""
	firstActive := profile.Normalize().Providers[0]
	if firstActive.ActiveAPIKeyID != "first" || firstActive.APIKey != "one" {
		t.Fatalf("blank active ID must select the first key: %+v", firstActive)
	}
}

func TestRouteProfileNormalizeDoesNotResurrectExplicitlyEmptyAPIKeys(t *testing.T) {
	provider := RouteProfile{Platform: kernel.PlatformClaude, Providers: []Provider{{
		ID: "p1", Name: "Alpha", Position: 1, APIKey: "deleted-secret", APIKeys: []ProviderAPIKey{}, ActiveAPIKeyID: "legacy",
	}}}.Normalize().Providers[0]
	if provider.APIKeys == nil || len(provider.APIKeys) != 0 || provider.ActiveAPIKeyID != "" || provider.APIKey != "" {
		t.Fatalf("explicitly empty API keys must stay empty: %+v", provider)
	}
}

func TestRouteProfileValidateAPIKeys(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
		want     string
	}{
		{name: "empty id", provider: Provider{APIKeys: []ProviderAPIKey{{Value: "secret"}}}, want: "ID 不能为空"},
		{name: "duplicate id", provider: Provider{APIKeys: []ProviderAPIKey{
			{ID: "same", Value: "one"}, {ID: " same ", Value: "two"},
		}}, want: "ID 重复"},
		{name: "empty value", provider: Provider{APIKeys: []ProviderAPIKey{{ID: "key", Value: " "}}}, want: "值不能为空"},
		{name: "dangling active id", provider: Provider{
			APIKeys: []ProviderAPIKey{{ID: "key", Value: "secret"}}, ActiveAPIKeyID: "missing",
		}, want: "当前 API Key 不存在"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.provider.ID = "p1"
			tt.provider.Name = "Alpha"
			tt.provider.Position = 1
			profile := RouteProfile{Platform: kernel.PlatformClaude, Providers: []Provider{tt.provider}}
			err := profile.Normalize().Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}

	emptyCredentialProfile := RouteProfile{Platform: kernel.PlatformClaude, Providers: []Provider{{
		ID: "p1", Name: "No Credential", Position: 1, APIURL: "https://local.example",
	}}}
	if err := emptyCredentialProfile.Normalize().Validate(); err != nil {
		t.Fatalf("empty-credential provider should remain valid: %v", err)
	}
}

func TestValidateConfigurationMappingTargets(t *testing.T) {
	provider := Provider{
		SupportedModels: map[string]bool{"exact": true, "vendor-*": true, "disabled-*": false},
		ModelMapping: map[string]string{
			"direct":     "exact",
			"wildcard":   "vendor-a",
			"dynamic-*":  "other-*",
			"alias":      "disabled-a",
			"disabled-a": "exact",
		},
	}
	errs := provider.ValidateConfiguration()
	if len(errs) != 1 || errs[0] != "模型映射无效：'alias' -> 'disabled-a'，目标模型 'disabled-a' 不在 supportedModels 中" {
		t.Fatalf("only the disabled target should fail, even when it is also a mapping key: %v", errs)
	}

	provider.SupportedModels = nil
	if errs := provider.ValidateConfiguration(); len(errs) != 0 {
		t.Fatalf("an empty whitelist should not restrict mapping targets: %v", errs)
	}
}
