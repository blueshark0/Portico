package domain

import (
	"strings"
	"testing"

	"portico/internal/shared/kernel"
)

func resolverTestProfile() RouteProfile {
	defaultID := kernel.ProviderID("p1")
	return RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: &defaultID,
		Providers: []Provider{
			{ID: "p1", Name: "default-p", APIURL: "https://a.example.com", APIKey: "k1", Position: 1},
			{ID: "p2", Name: "limited-p", APIURL: "https://b.example.com", APIKey: "k2", Position: 2,
				SupportedModels: map[string]bool{"claude-opus-4": true}},
			{ID: "p3", Name: "broken-p", APIURL: "", APIKey: "", Position: 3},
			{ID: "p4", Name: "archived-p", APIURL: "https://c.example.com", APIKey: "k4", Position: 4, Archived: true},
		},
	}
}

func TestResolveProvider(t *testing.T) {
	profile := resolverTestProfile()

	tests := []struct {
		name         string
		boundID      kernel.ProviderID // 空表示会话未绑定，走默认供应商
		model        string
		wantProvider string
		wantErr      string
	}{
		{name: "unbound session resolves default", model: "claude-sonnet-4", wantProvider: "default-p"},
		{name: "bound provider by id", boundID: "p2", model: "claude-opus-4", wantProvider: "limited-p"},
		{name: "unknown id", boundID: "ghost", wantErr: "已不存在"},
		{name: "incomplete configuration", boundID: "p3", wantErr: "配置不完整"},
		{name: "unsupported model", boundID: "p2", model: "claude-sonnet-4", wantErr: "不支持模型"},
		{name: "empty model skips support check", boundID: "p2", model: "", wantProvider: "limited-p"},
		{name: "archived provider is unreachable", boundID: "p4", wantErr: "已归档"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var provider *Provider
			var err error
			if tt.boundID.IsZero() {
				provider, err = profile.ResolveDefaultProvider(tt.model)
			} else {
				provider, err = profile.ResolveBoundProvider(tt.boundID, tt.model)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if provider.Name != tt.wantProvider {
				t.Fatalf("provider = %s, want %s", provider.Name, tt.wantProvider)
			}
		})
	}
}

// 绑定只认标识：改名不影响解析，删除后同名重建得到的新供应商也不会被旧绑定命中。
func TestResolveBoundProviderIgnoresNames(t *testing.T) {
	profile := resolverTestProfile()
	profile.Providers[1].Name = "renamed"
	provider, err := profile.ResolveBoundProvider("p2", "claude-opus-4")
	if err != nil || provider.Name != "renamed" {
		t.Fatalf("renamed provider must still resolve by id: provider=%+v err=%v", provider, err)
	}

	profile.Providers[1] = Provider{ID: "p2-recreated", Name: "limited-p", APIURL: "https://new.example.com", APIKey: "k", Position: 2}
	if _, err := profile.ResolveBoundProvider("p2", ""); err == nil {
		t.Fatal("a recreated provider with the same name must not inherit the old binding")
	}
}

func TestResolveProviderUsesEffectiveAPIKey(t *testing.T) {
	defaultID := kernel.ProviderID("p1")
	profile := RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: &defaultID,
		Providers: []Provider{{
			ID: "p1", Name: "multi-key", APIURL: "https://a.example.com", APIKey: "stale", Position: 1,
			APIKeys: []ProviderAPIKey{{ID: "one", Value: "first"}, {ID: "two", Value: "selected"}}, ActiveAPIKeyID: "two",
		}},
	}
	provider, err := profile.ResolveDefaultProvider("any")
	if err != nil {
		t.Fatalf("ResolveDefaultProvider with selected key: %v", err)
	}
	if got := provider.EffectiveAPIKey(); got != "selected" {
		t.Fatalf("EffectiveAPIKey() = %q, want selected", got)
	}

	profile.Providers[0].APIKeys = []ProviderAPIKey{}
	profile.Providers[0].ActiveAPIKeyID = ""
	if _, err := profile.ResolveDefaultProvider("any"); err == nil || !strings.Contains(err.Error(), "配置不完整") {
		t.Fatalf("empty key collection must not use stale APIKey mirror, got %v", err)
	}
}

func TestResolveProviderWithoutDefault(t *testing.T) {
	profile := RouteProfile{Platform: kernel.PlatformClaude}
	if _, err := profile.ResolveDefaultProvider("any"); err == nil || !strings.Contains(err.Error(), "默认供应商") {
		t.Fatalf("expected missing default provider error, got %v", err)
	}
}

func TestResolveProviderArchivedDefault(t *testing.T) {
	defaultID := kernel.ProviderID("p9")
	profile := RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: &defaultID,
		Providers: []Provider{
			{ID: "p9", Name: "default-p", APIURL: "https://a.example.com", APIKey: "k1", Position: 1, Archived: true},
		},
	}
	if _, err := profile.ResolveDefaultProvider("claude-sonnet-4"); err == nil || !strings.Contains(err.Error(), "已归档") {
		t.Fatalf("expected archived default provider error, got %v", err)
	}
}

func TestPlanModelRewrite(t *testing.T) {
	mapped := Provider{ModelMapping: map[string]string{"claude-*": "vendor/claude-*"}}
	plain := Provider{}

	tests := []struct {
		name          string
		provider      *Provider
		model         string
		bodyHasModel  bool
		forceRewrite  bool
		wantEffective string
		wantRewrite   bool
	}{
		{name: "mapped model rewrites body", provider: &mapped, model: "claude-sonnet-4", bodyHasModel: true,
			wantEffective: "vendor/claude-sonnet-4", wantRewrite: true},
		{name: "mapped model without body field", provider: &mapped, model: "claude-sonnet-4", bodyHasModel: false,
			wantEffective: "vendor/claude-sonnet-4", wantRewrite: false},
		{name: "unmapped model passes through", provider: &plain, model: "claude-sonnet-4", bodyHasModel: true,
			wantEffective: "claude-sonnet-4", wantRewrite: false},
		{name: "force rewrite normalizes even unmapped", provider: &plain, model: "gemini-2.5-pro", bodyHasModel: true, forceRewrite: true,
			wantEffective: "gemini-2.5-pro", wantRewrite: true},
		{name: "empty model never rewrites", provider: &mapped, model: "", bodyHasModel: true, forceRewrite: true,
			wantEffective: "", wantRewrite: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.provider.PlanModelRewrite(tt.model, tt.bodyHasModel, tt.forceRewrite)
			if got.EffectiveModel != tt.wantEffective || got.ShouldRewriteBody != tt.wantRewrite {
				t.Fatalf("PlanModelRewrite = %+v, want effective=%q rewrite=%v", got, tt.wantEffective, tt.wantRewrite)
			}
		})
	}
}
