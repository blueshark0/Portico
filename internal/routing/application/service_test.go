package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

type routingRepoStub struct {
	getProfileCalls  int
	saveProfileCalls int
	profiles         map[kernel.Platform]domain.RouteProfile
}

func (r *routingRepoStub) GetProfile(_ context.Context, platform kernel.Platform) (domain.RouteProfile, error) {
	r.getProfileCalls++
	return r.profiles[platform], nil
}

func (r *routingRepoStub) SaveProfile(_ context.Context, profile domain.RouteProfile) (domain.RouteProfile, error) {
	r.saveProfileCalls++
	r.profiles[profile.Platform] = profile.Normalize()
	return r.profiles[profile.Platform], nil
}

func (r *routingRepoStub) GetAppPreferences(_ context.Context) (domain.AppPreferences, error) {
	return domain.DefaultAppPreferences(), nil
}

func (r *routingRepoStub) SaveAppPreferences(_ context.Context, preferences domain.AppPreferences) (domain.AppPreferences, error) {
	return preferences, nil
}

func (r *routingRepoStub) ReplaceAll(_ context.Context, _ domain.AppPreferences, profiles []domain.RouteProfile) error {
	for _, profile := range profiles {
		r.profiles[profile.Platform] = profile.Normalize()
	}
	return nil
}

func TestServiceGetProfileUsesCache(t *testing.T) {
	archivedAt := time.Date(2026, 10, 22, 14, 32, 0, 0, time.UTC)
	repo := &routingRepoStub{
		profiles: map[kernel.Platform]domain.RouteProfile{
			kernel.PlatformClaude: {
				Platform: kernel.PlatformClaude,
				Providers: []domain.Provider{
					{ID: "p1", Name: "alpha", Position: 1, Archived: true, ArchivedAt: &archivedAt},
				},
			},
		},
	}
	service := NewService(repo)

	first, err := service.GetProfile(context.Background(), kernel.PlatformClaude.String())
	if err != nil {
		t.Fatalf("first get profile: %v", err)
	}
	first.Providers[0].Name = "mutated"
	*first.Providers[0].ArchivedAt = first.Providers[0].ArchivedAt.Add(time.Hour)

	second, err := service.GetProfile(context.Background(), kernel.PlatformClaude.String())
	if err != nil {
		t.Fatalf("second get profile: %v", err)
	}

	if repo.getProfileCalls != 1 {
		t.Fatalf("expected 1 repo call, got %d", repo.getProfileCalls)
	}
	if second.Providers[0].Name != "alpha" {
		t.Fatalf("expected cached profile clone, got %+v", second.Providers[0])
	}
	if second.Providers[0].ArchivedAt == nil || !second.Providers[0].ArchivedAt.Equal(archivedAt) {
		t.Fatalf("expected cached archived timestamp clone, got %v", second.Providers[0].ArchivedAt)
	}
}

func TestServiceSaveProfileRefreshesCache(t *testing.T) {
	repo := &routingRepoStub{
		profiles: map[kernel.Platform]domain.RouteProfile{
			kernel.PlatformClaude: {
				Platform:          kernel.PlatformClaude,
				DefaultProviderID: idPtr("p1"),
				Providers: []domain.Provider{
					{ID: "p1", Name: "alpha", Position: 1},
				},
			},
		},
	}
	service := NewService(repo)

	saved, err := service.SaveProfile(context.Background(), domain.RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p1"),
		Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", Position: 1, APIURL: "https://example.com", APIKey: "secret"},
		},
	})
	if err != nil {
		t.Fatalf("save profile: %v", err)
	}
	if repo.saveProfileCalls != 1 {
		t.Fatalf("expected save to hit repo once, got %d", repo.saveProfileCalls)
	}
	if repo.getProfileCalls != 1 {
		t.Fatalf("expected save validation to read repo once, got %d", repo.getProfileCalls)
	}

	profile, err := service.GetProfile(context.Background(), kernel.PlatformClaude.String())
	if err != nil {
		t.Fatalf("get cached saved profile: %v", err)
	}
	if repo.getProfileCalls != 1 {
		t.Fatalf("expected cached read after save, got %d repo reads", repo.getProfileCalls)
	}
	if profile.Providers[0].APIURL != saved.Providers[0].APIURL {
		t.Fatalf("expected cache to be refreshed with saved profile, got %+v", profile.Providers[0])
	}
}

func TestServiceSaveProfileAssignsIDsToNewProviders(t *testing.T) {
	repo := &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{
		kernel.PlatformClaude: {Platform: kernel.PlatformClaude, Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", Position: 1},
		}},
	}}
	service := NewService(repo)

	saved, err := service.SaveProfile(context.Background(), domain.RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []domain.Provider{
			{ID: "", Name: "fresh", Position: 1},
			{ID: "p1", Name: "alpha", Position: 2},
			{ID: "", Name: "other", Position: 3},
		},
	})
	if err != nil {
		t.Fatalf("save profile: %v", err)
	}
	fresh, other := saved.Providers[0].ID, saved.Providers[2].ID
	if fresh.IsZero() || other.IsZero() || fresh == other || fresh == "p1" || other == "p1" {
		t.Fatalf("新建供应商必须各自得到全新标识: fresh=%q other=%q", fresh, other)
	}
	if saved.Providers[1].ID != "p1" {
		t.Fatalf("已有供应商的标识不得变化: %q", saved.Providers[1].ID)
	}
}

// 同名重建的供应商不能继承旧会话绑定。
func TestServiceSaveProfileRecreatedProviderGetsNewID(t *testing.T) {
	repo := &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{
		kernel.PlatformClaude: {Platform: kernel.PlatformClaude, Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", Position: 1},
		}},
	}}
	service := NewService(repo)
	ctx := context.Background()

	if _, err := service.SaveProfile(ctx, domain.RouteProfile{Platform: kernel.PlatformClaude}); err != nil {
		t.Fatalf("delete provider: %v", err)
	}
	saved, err := service.SaveProfile(ctx, domain.RouteProfile{
		Platform:  kernel.PlatformClaude,
		Providers: []domain.Provider{{Name: "alpha", Position: 1}},
	})
	if err != nil {
		t.Fatalf("recreate provider: %v", err)
	}
	if got := saved.Providers[0].ID; got.IsZero() || got == "p1" {
		t.Fatalf("同名重建必须得到新标识，得到 %q", got)
	}
}

func TestServiceSaveProfileRejectsUnknownIDs(t *testing.T) {
	repo := &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{
		kernel.PlatformClaude: {Platform: kernel.PlatformClaude, Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", Position: 1},
		}},
	}}
	service := NewService(repo)

	// 陈旧页面提交已被删除的标识，或界面自造标识，都不能落库。
	_, err := service.SaveProfile(context.Background(), domain.RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", Position: 1},
			{ID: "deleted-elsewhere", Name: "ghost", Position: 2},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "不存在或已被删除") {
		t.Fatalf("expected unknown id to be rejected, got %v", err)
	}
	if repo.saveProfileCalls != 0 {
		t.Fatalf("rejected save must not persist, got %d calls", repo.saveProfileCalls)
	}
}

func TestServiceReplaceAllRejectsInvalidSnapshotIDs(t *testing.T) {
	newRepo := func() *routingRepoStub {
		return &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{}}
	}
	cases := []struct {
		name     string
		profiles []domain.RouteProfile
		want     string
	}{
		{
			name: "empty id",
			profiles: []domain.RouteProfile{{Platform: kernel.PlatformClaude, Providers: []domain.Provider{
				{Name: "alpha", Position: 1},
			}}},
			want: "provider id is required",
		},
		{
			name: "same id on two platforms",
			profiles: []domain.RouteProfile{
				{Platform: kernel.PlatformClaude, Providers: []domain.Provider{{ID: "shared", Name: "alpha", Position: 1}}},
				{Platform: kernel.PlatformCodex, Providers: []domain.Provider{{ID: "shared", Name: "alpha", Position: 1}}},
			},
			want: "同时出现在",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRepo()
			err := NewService(repo).ReplaceAll(context.Background(), domain.DefaultAppPreferences(), tc.profiles...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
			if len(repo.profiles) != 0 {
				t.Fatalf("rejected snapshot must not persist: %+v", repo.profiles)
			}
		})
	}
}

func idPtr(value kernel.ProviderID) *kernel.ProviderID {
	return &value
}

func TestServiceModelMappingSchemeLifecycle(t *testing.T) {
	repo := &routingRepoStub{
		profiles: map[kernel.Platform]domain.RouteProfile{
			kernel.PlatformClaude: {
				Platform: kernel.PlatformClaude,
				Providers: []domain.Provider{
					{ID: "p1", Name: "alpha", Position: 1},
				},
			},
		},
	}
	service := NewService(repo)
	ctx := context.Background()

	saved, err := service.SaveModelMappingScheme(ctx, "claude", "p1", "", domain.ModelMappingScheme{
		Name: "Daily", Mapping: map[string]string{"claude-*": "vendor/claude-*"},
	}, false)
	if err != nil {
		t.Fatalf("create inactive scheme: %v", err)
	}
	if saved.Providers[0].ActiveModelMappingScheme != "" || len(saved.Providers[0].ModelMapping) != 0 {
		t.Fatalf("new scheme must not activate itself: %+v", saved.Providers[0])
	}

	saved, err = service.SetActiveModelMappingScheme(ctx, "claude", "p1", "Daily")
	if err != nil {
		t.Fatalf("activate scheme: %v", err)
	}
	if got := saved.Providers[0].ModelMapping["claude-*"]; got != "vendor/claude-*" {
		t.Fatalf("active scheme mirror not updated: %q", got)
	}

	_, err = service.SaveModelMappingScheme(ctx, "claude", "p1", "", domain.ModelMappingScheme{
		Name: "daily", Mapping: map[string]string{},
	}, false)
	if err == nil {
		t.Fatal("expected case-insensitive duplicate scheme name to fail")
	}

	saved, err = service.SaveModelMappingScheme(ctx, "claude", "p1", "", domain.ModelMappingScheme{
		Name: "Deep", Mapping: map[string]string{"claude-sonnet-4-5": "vendor/opus"},
	}, true)
	if err != nil {
		t.Fatalf("save and activate second scheme: %v", err)
	}
	if saved.Providers[0].ActiveModelMappingScheme != "Deep" || saved.Providers[0].ModelMapping["claude-sonnet-4-5"] != "vendor/opus" {
		t.Fatalf("second scheme was not activated: %+v", saved.Providers[0])
	}

	saved, err = service.SaveModelMappingScheme(ctx, "claude", "p1", "Deep", domain.ModelMappingScheme{
		Name: "Deep Reasoning", Mapping: map[string]string{"claude-sonnet-4-5": "vendor/opus-next"},
	}, false)
	if err != nil {
		t.Fatalf("rename active scheme: %v", err)
	}
	provider := saved.Providers[0]
	if provider.ActiveModelMappingScheme != "Deep Reasoning" || provider.ModelMapping["claude-sonnet-4-5"] != "vendor/opus-next" {
		t.Fatalf("active scheme rename/edit not mirrored: %+v", provider)
	}

	beforeFailedDelete := repo.saveProfileCalls
	if _, err := service.DeleteModelMappingScheme(ctx, "claude", "p1", "Deep Reasoning"); err == nil {
		t.Fatal("expected deleting active scheme to fail")
	}
	if repo.saveProfileCalls != beforeFailedDelete {
		t.Fatal("failed delete must not persist a mutation")
	}

	saved, err = service.SetActiveModelMappingScheme(ctx, "claude", "p1", "")
	if err != nil {
		t.Fatalf("deactivate mapping: %v", err)
	}
	if saved.Providers[0].ActiveModelMappingScheme != "" || len(saved.Providers[0].ModelMapping) != 0 {
		t.Fatalf("deactivation must clear only the active mirror: %+v", saved.Providers[0])
	}
	if len(saved.Providers[0].ModelMappingSchemes) != 2 {
		t.Fatalf("deactivation must preserve schemes: %+v", saved.Providers[0].ModelMappingSchemes)
	}

	saved, err = service.DeleteModelMappingScheme(ctx, "claude", "p1", "Deep Reasoning")
	if err != nil {
		t.Fatalf("delete inactive scheme: %v", err)
	}
	if len(saved.Providers[0].ModelMappingSchemes) != 1 || saved.Providers[0].ModelMappingSchemes[0].Name != "Daily" {
		t.Fatalf("unexpected schemes after delete: %+v", saved.Providers[0].ModelMappingSchemes)
	}

	saved.Providers[0].ModelMappingSchemes[0].Mapping["claude-*"] = "mutated/*"
	cached, err := service.GetProfile(ctx, "claude")
	if err != nil {
		t.Fatalf("get cached profile: %v", err)
	}
	if got := cached.Providers[0].ModelMappingSchemes[0].Mapping["claude-*"]; got != "vendor/claude-*" {
		t.Fatalf("cached scheme map was mutated through returned profile: %q", got)
	}
}

func TestServiceCopyModelMappingSchemeAcrossProviders(t *testing.T) {
	repo := &routingRepoStub{
		profiles: map[kernel.Platform]domain.RouteProfile{
			kernel.PlatformClaude: {
				Platform: kernel.PlatformClaude,
				Providers: []domain.Provider{
					{ID: "p1", Name: "target", Position: 1, ModelMappingSchemes: []domain.ModelMappingScheme{
						{Name: "Current", Mapping: map[string]string{"claude-haiku-*": "target/haiku-*"}},
					}, ActiveModelMappingScheme: "Current"},
					{ID: "p2", Name: "backup", Position: 2, ModelMappingSchemes: []domain.ModelMappingScheme{
						{Name: "Deep", Mapping: map[string]string{
							"claude-sonnet-4-5": "backup/opus",
							"claude-*":          "backup/*",
						}},
					}},
				},
			},
		},
	}
	service := NewService(repo)
	ctx := context.Background()

	saved, err := service.CopyModelMappingScheme(ctx, "claude", "p2", "Deep", "p1", " Deep Copy ")
	if err != nil {
		t.Fatalf("copy across providers: %v", err)
	}
	target := saved.FindProviderByID("p1")
	source := saved.FindProviderByID("p2")
	if target == nil || source == nil || len(target.ModelMappingSchemes) != 2 {
		t.Fatalf("unexpected copied profile: %+v", saved)
	}
	copied := target.ModelMappingSchemes[1]
	if copied.Name != "Deep Copy" || copied.Mapping["claude-sonnet-4-5"] != "backup/opus" ||
		copied.Mapping["claude-*"] != "backup/*" {
		t.Fatalf("copy did not preserve trimmed name and rules: %+v", copied)
	}
	if copied.CopiedFromProviderID != "p2" || copied.CopiedFromProviderName != "backup" ||
		copied.CopiedFromSchemeName != "Deep" {
		t.Fatalf("copy provenance not recorded: %+v", copied)
	}
	if target.ActiveModelMappingScheme != "Current" || target.ModelMapping["claude-haiku-*"] != "target/haiku-*" {
		t.Fatalf("copy must not change the active target scheme: %+v", target)
	}

	copied.Mapping["claude-*"] = "mutated/*"
	if got := source.ModelMappingSchemes[0].Mapping["claude-*"]; got != "backup/*" {
		t.Fatalf("source mapping mutated through copy: %q", got)
	}
	cached, err := service.GetProfile(ctx, "claude")
	if err != nil {
		t.Fatalf("get cached profile: %v", err)
	}
	if got := cached.FindProviderByID("p1").ModelMappingSchemes[1].Mapping["claude-*"]; got != "backup/*" {
		t.Fatalf("cached copy mutated through returned profile: %q", got)
	}

	saved, err = service.SaveModelMappingScheme(ctx, "claude", "p1", "Deep Copy", domain.ModelMappingScheme{
		Name: "Renamed Copy", Mapping: map[string]string{"claude-opus-*": "target/opus-*"},
	}, false)
	if err != nil {
		t.Fatalf("edit copied scheme: %v", err)
	}
	edited := saved.FindProviderByID("p1").ModelMappingSchemes[1]
	if edited.CopiedFromProviderID != "p2" || edited.CopiedFromProviderName != "backup" ||
		edited.CopiedFromSchemeName != "Deep" || edited.Mapping["claude-opus-*"] != "target/opus-*" {
		t.Fatalf("editing copy lost provenance or saved wrong rules: %+v", edited)
	}

	before := repo.saveProfileCalls
	for _, test := range []struct {
		name             string
		sourceProviderID kernel.ProviderID
		sourceScheme     string
		targetProviderID kernel.ProviderID
		targetScheme     string
	}{
		{name: "same provider", sourceProviderID: "p2", sourceScheme: "Deep", targetProviderID: "p2", targetScheme: "Copy"},
		{name: "duplicate", sourceProviderID: "p2", sourceScheme: "Deep", targetProviderID: "p1", targetScheme: "current"},
		{name: "missing source scheme", sourceProviderID: "p2", sourceScheme: "Missing", targetProviderID: "p1", targetScheme: "Copy"},
		{name: "missing source provider", sourceProviderID: "p99", sourceScheme: "Deep", targetProviderID: "p1", targetScheme: "Copy"},
		{name: "empty name", sourceProviderID: "p2", sourceScheme: "Deep", targetProviderID: "p1", targetScheme: " "},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := service.CopyModelMappingScheme(
				ctx, "claude", test.sourceProviderID, test.sourceScheme, test.targetProviderID, test.targetScheme,
			); err == nil {
				t.Fatal("expected copy to fail")
			}
		})
	}
	if repo.saveProfileCalls != before {
		t.Fatalf("failed copies must not persist changes: before=%d after=%d", before, repo.saveProfileCalls)
	}
}

func TestServiceDefaultProviderSwitchPreservesPerProviderSchemes(t *testing.T) {
	repo := &routingRepoStub{
		profiles: map[kernel.Platform]domain.RouteProfile{
			kernel.PlatformClaude: {
				Platform:          kernel.PlatformClaude,
				DefaultProviderID: idPtr("p1"),
				Providers: []domain.Provider{
					{ID: "p1", Name: "alpha", Position: 1, ModelMappingSchemes: []domain.ModelMappingScheme{
						{Name: "Alpha Daily", Mapping: map[string]string{"claude-*": "alpha/*"}},
					}, ActiveModelMappingScheme: "Alpha Daily"},
					{ID: "p2", Name: "beta", Position: 2, ModelMappingSchemes: []domain.ModelMappingScheme{
						{Name: "Beta Daily", Mapping: map[string]string{"claude-*": "beta/*"}},
					}, ActiveModelMappingScheme: "Beta Daily"},
				},
			},
		},
	}
	service := NewService(repo)
	profile, err := service.GetProfile(context.Background(), "claude")
	if err != nil {
		t.Fatalf("get profile: %v", err)
	}
	profile.DefaultProviderID = idPtr("p2")
	saved, err := service.SaveProfile(context.Background(), profile)
	if err != nil {
		t.Fatalf("switch default provider: %v", err)
	}
	if saved.Providers[0].ActiveModelMappingScheme != "Alpha Daily" || saved.Providers[1].ActiveModelMappingScheme != "Beta Daily" {
		t.Fatalf("default switch changed provider schemes: %+v", saved.Providers)
	}
	if saved.Providers[0].ModelMapping["claude-*"] != "alpha/*" || saved.Providers[1].ModelMapping["claude-*"] != "beta/*" {
		t.Fatalf("default switch changed active mirrors: %+v", saved.Providers)
	}
}

func TestCloneRouteProfileDeepCopiesAPIKeys(t *testing.T) {
	profile := domain.RouteProfile{Platform: kernel.PlatformClaude, Providers: []domain.Provider{{
		ID: "p1", Name: "alpha", Position: 1,
		APIKeys: []domain.ProviderAPIKey{{ID: "daily", Value: "secret", Note: "note"}},
	}}}
	cloned := cloneRouteProfile(profile)
	cloned.Providers[0].APIKeys[0].Value = "changed"
	cloned.Providers[0].APIKeys[0].Note = "changed"
	if profile.Providers[0].APIKeys[0].Value != "secret" || profile.Providers[0].APIKeys[0].Note != "note" {
		t.Fatalf("clone aliases source API keys: %+v", profile.Providers[0].APIKeys)
	}
	profile.Providers[0].APIKeys[0].ID = "changed"
	if cloned.Providers[0].APIKeys[0].ID != "daily" {
		t.Fatalf("source mutation leaked into clone: %+v", cloned.Providers[0].APIKeys)
	}

	profile.Providers[0].APIKeys = []domain.ProviderAPIKey{}
	if cloned := cloneRouteProfile(profile); cloned.Providers[0].APIKeys == nil {
		t.Fatal("clone must preserve an explicitly empty API key collection")
	}
	profile.Providers[0].APIKeys = nil
	if cloned := cloneRouteProfile(profile); cloned.Providers[0].APIKeys != nil {
		t.Fatal("clone must preserve a legacy nil API key collection")
	}
}

type retiredRecorder struct {
	calls []string
}

func (r *retiredRecorder) ProvidersRetired(platform kernel.Platform, ids []kernel.ProviderID) {
	for _, id := range ids {
		r.calls = append(r.calls, platform.String()+":"+id.String())
	}
}

func TestServiceNotifiesRetiredProviders(t *testing.T) {
	base := func() domain.RouteProfile {
		return domain.RouteProfile{Platform: kernel.PlatformClaude, Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", Position: 1},
			{ID: "p2", Name: "beta", Position: 2},
			{ID: "p3", Name: "gamma", Position: 3, Archived: true},
		}}
	}
	cases := []struct {
		name   string
		mutate func(*domain.RouteProfile)
		want   string
	}{
		{name: "delete", mutate: func(p *domain.RouteProfile) { p.Providers = p.Providers[1:] }, want: "claude:p1"},
		{name: "archive", mutate: func(p *domain.RouteProfile) { p.Providers[1].Archived = true }, want: "claude:p2"},
		{name: "delete already archived", mutate: func(p *domain.RouteProfile) { p.Providers = p.Providers[:2] }, want: "claude:p3"},
		{name: "rename keeps bindings", mutate: func(p *domain.RouteProfile) { p.Providers[0].Name = "alpha renamed" }, want: ""},
		{name: "config change keeps bindings", mutate: func(p *domain.RouteProfile) { p.Providers[0].APIURL = "https://changed" }, want: ""},
		{name: "restore is not retirement", mutate: func(p *domain.RouteProfile) { p.Providers[2].Archived = false }, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{kernel.PlatformClaude: base()}}
			service := NewService(repo)
			recorder := &retiredRecorder{}
			service.RegisterProviderLifecycleSink(recorder)

			next := base()
			tc.mutate(&next)
			if _, err := service.SaveProfile(context.Background(), next); err != nil {
				t.Fatalf("save: %v", err)
			}
			if got := strings.Join(recorder.calls, ","); got != tc.want {
				t.Fatalf("retired = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServiceDoesNotNotifyWhenSaveFails(t *testing.T) {
	repo := &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{kernel.PlatformClaude: {
		Platform: kernel.PlatformClaude, Providers: []domain.Provider{{ID: "p1", Name: "alpha", Position: 1}},
	}}}
	service := NewService(repo)
	recorder := &retiredRecorder{}
	service.RegisterProviderLifecycleSink(recorder)

	// 用未知标识触发保存失败，同时模拟删除原供应商。
	_, err := service.SaveProfile(context.Background(), domain.RouteProfile{
		Platform:  kernel.PlatformClaude,
		Providers: []domain.Provider{{ID: "ghost", Name: "ghost", Position: 1}},
	})
	if err == nil {
		t.Fatal("expected save to fail")
	}
	if len(recorder.calls) != 0 {
		t.Fatalf("failed save must not notify, got %v", recorder.calls)
	}
}

// 恢复快照时，即使新旧供应商同名，也要通知会话服务解除旧标识的绑定。
func TestServiceReplaceAllNotifiesRetiredProvidersPerPlatform(t *testing.T) {
	repo := &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{
		kernel.PlatformClaude: {Platform: kernel.PlatformClaude, Providers: []domain.Provider{
			{ID: "local-alpha", Name: "alpha", Position: 1},
			{ID: "kept", Name: "kept", Position: 2},
		}},
		kernel.PlatformCodex: {Platform: kernel.PlatformCodex, Providers: []domain.Provider{
			{ID: "codex-old", Name: "old", Position: 1},
		}},
	}}
	service := NewService(repo)
	recorder := &retiredRecorder{}
	service.RegisterProviderLifecycleSink(recorder)

	err := service.ReplaceAll(context.Background(), domain.DefaultAppPreferences(),
		domain.RouteProfile{Platform: kernel.PlatformClaude, Providers: []domain.Provider{
			{ID: "remote-alpha", Name: "alpha", Position: 1},
			{ID: "kept", Name: "kept renamed", Position: 2},
		}},
		domain.RouteProfile{Platform: kernel.PlatformCodex},
		domain.RouteProfile{Platform: kernel.PlatformGemini},
	)
	if err != nil {
		t.Fatalf("ReplaceAll: %v", err)
	}
	if got := strings.Join(recorder.calls, ","); got != "claude:local-alpha,codex:codex-old" {
		t.Fatalf("retired = %q", got)
	}
}

// 供应商可以互换名称，保存后名称仍须在平台内唯一。
func TestServiceSaveProfileAllowsRenaming(t *testing.T) {
	repo := &routingRepoStub{profiles: map[kernel.Platform]domain.RouteProfile{kernel.PlatformClaude: {
		Platform: kernel.PlatformClaude, Providers: []domain.Provider{
			{ID: "p1", Name: "alpha", Position: 1},
			{ID: "p2", Name: "beta", Position: 2},
		},
	}}}
	service := NewService(repo)
	recorder := &retiredRecorder{}
	service.RegisterProviderLifecycleSink(recorder)
	ctx := context.Background()

	saved, err := service.SaveProfile(ctx, domain.RouteProfile{Platform: kernel.PlatformClaude, Providers: []domain.Provider{
		{ID: "p1", Name: "beta", Position: 1},
		{ID: "p2", Name: "alpha", Position: 2},
	}})
	if err != nil {
		t.Fatalf("swap names: %v", err)
	}
	if saved.Providers[0].ID != "p1" || saved.Providers[0].Name != "beta" || saved.Providers[1].Name != "alpha" {
		t.Fatalf("rename did not keep ids: %+v", saved.Providers)
	}
	if len(recorder.calls) != 0 {
		t.Fatalf("rename must not retire providers: %v", recorder.calls)
	}

	_, err = service.SaveProfile(ctx, domain.RouteProfile{Platform: kernel.PlatformClaude, Providers: []domain.Provider{
		{ID: "p1", Name: "Same", Position: 1},
		{ID: "p2", Name: " same ", Position: 2},
	}})
	if err == nil || !strings.Contains(err.Error(), "duplicate provider name") {
		t.Fatalf("expected duplicate name to be rejected, got %v", err)
	}
}

func TestCloneRouteProfileCopiesModelMaps(t *testing.T) {
	profile := domain.RouteProfile{Providers: []domain.Provider{
		{SupportedModels: map[string]bool{"allowed": true, "disabled": false}, ModelMapping: map[string]string{"alias": "allowed"}},
		{},
	}}
	cloned := cloneRouteProfile(profile)
	provider := cloned.Providers[0]
	if enabled, ok := provider.SupportedModels["disabled"]; !ok || enabled {
		t.Fatalf("disabled model missing or enabled: %+v", provider.SupportedModels)
	}
	if !provider.SupportedModels["allowed"] || provider.ModelMapping["alias"] != "allowed" {
		t.Fatalf("cloned model settings changed: %+v", provider)
	}
	delete(provider.SupportedModels, "allowed")
	provider.ModelMapping["alias"] = "changed"
	if !profile.Providers[0].SupportedModels["allowed"] || profile.Providers[0].ModelMapping["alias"] != "allowed" {
		t.Fatal("cloned model settings alias the source")
	}
	if cloned.Providers[1].SupportedModels == nil || cloned.Providers[1].ModelMapping == nil {
		t.Fatal("missing model settings must become writable maps")
	}
}
