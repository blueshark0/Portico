package infrastructure

import (
	"testing"

	sessionapp "portico/internal/sessions/application"
	"portico/internal/shared/kernel"
)

func newRetirementTestCache(t *testing.T) (*Cache, *sessionapp.Service, *SQLiteRepository) {
	t.Helper()
	repo, cleanup := newSessionRepositoryForTest(t)
	t.Cleanup(cleanup)
	service := sessionapp.NewService(repo)
	return NewCache(service), service, repo
}

func bindForTest(t *testing.T, cache *Cache, platform, sessionID string, providerID kernel.ProviderID) {
	t.Helper()
	if err := cache.BindSessionToProvider(platform, sessionID, providerID); err != nil {
		t.Fatalf("bind %s/%s: %v", platform, sessionID, err)
	}
}

func assertBinding(t *testing.T, cache *Cache, repo *SQLiteRepository, platform, sessionID string, want kernel.ProviderID) {
	t.Helper()
	if got, err := cache.GetSessionProvider(platform, sessionID); err != nil || got != want {
		t.Fatalf("cache %s/%s = %q err=%v, want %q", platform, sessionID, got, err, want)
	}
	if got, err := repo.GetSessionProvider(platform, sessionID); err != nil || got != want {
		t.Fatalf("db %s/%s = %q err=%v, want %q", platform, sessionID, got, err, want)
	}
}

func TestUnbindProvidersClearsOnlyRetiredProviders(t *testing.T) {
	cache, service, repo := newRetirementTestCache(t)
	bindForTest(t, cache, "claude", "s1", "pa")
	bindForTest(t, cache, "claude", "s2", "pb")
	bindForTest(t, cache, "codex", "s3", "pa") // 同一标识只会出现在一个平台，这里只验证平台隔离

	if err := service.UnbindProviders("claude", []kernel.ProviderID{"pa"}); err != nil {
		t.Fatalf("UnbindProviders: %v", err)
	}
	assertBinding(t, cache, repo, "claude", "s1", "")
	assertBinding(t, cache, repo, "claude", "s2", "pb")
	assertBinding(t, cache, repo, "codex", "s3", "pa")
}

// 已绑定会话在供应商退役时仍有在途请求：转发前拿到的 generation 已经过期，
// 随后写回的续期与绑定都必须被丢弃，不能把会话重新绑回已删除的供应商。
func TestUnbindProvidersDropsStaleWritesOfBoundSessions(t *testing.T) {
	cache, service, repo := newRetirementTestCache(t)
	bindForTest(t, cache, "claude", "s1", "pa")
	provider, generation, err := cache.GetSessionProviderSnapshot("claude", "s1")
	if err != nil || provider != "pa" {
		t.Fatalf("snapshot = %q err=%v", provider, err)
	}

	if err := service.UnbindProviders("claude", []kernel.ProviderID{"pa"}); err != nil {
		t.Fatalf("UnbindProviders: %v", err)
	}

	if current, persist := cache.RecordSessionSuccessGeneration("claude", "s1", "pa", generation); current || persist {
		t.Fatalf("stale renewal accepted: current=%v persist=%v", current, persist)
	}
	if err := cache.BindSessionToProviderGeneration("claude", "s1", "pa", generation); err != nil {
		t.Fatalf("stale bind: %v", err)
	}
	assertBinding(t, cache, repo, "claude", "s1", "")
}

// 启动对账：库里指向已不存在供应商的绑定（崩溃窗口或升级迁移遗留）被解除。
func TestReconcileProvidersRemovesDanglingBindings(t *testing.T) {
	cache, service, repo := newRetirementTestCache(t)
	bindForTest(t, cache, "claude", "live", "pa")
	bindForTest(t, cache, "claude", "dangling", "deleted")
	bindForTest(t, cache, "codex", "other-platform", "deleted")

	if err := service.ReconcileProviders("claude", []kernel.ProviderID{"pa", "pb"}); err != nil {
		t.Fatalf("ReconcileProviders: %v", err)
	}
	assertBinding(t, cache, repo, "claude", "live", "pa")
	assertBinding(t, cache, repo, "claude", "dangling", "")
	assertBinding(t, cache, repo, "codex", "other-platform", "deleted")

	// 平台下没有任何可用供应商时，该平台的绑定全部解除。
	if err := service.ReconcileProviders("claude", nil); err != nil {
		t.Fatalf("ReconcileProviders(empty): %v", err)
	}
	assertBinding(t, cache, repo, "claude", "live", "")
}

func TestCacheInvalidateProvidersAdvancesGenerationOnlyForMatches(t *testing.T) {
	cache, _, _ := newRetirementTestCache(t)
	bindForTest(t, cache, "claude", "match", "pa")
	bindForTest(t, cache, "claude", "keep", "pb")
	bindForTest(t, cache, "codex", "other", "pa")
	before := map[string]uint64{
		"claude:match": cache.SessionGeneration("claude", "match"),
		"claude:keep":  cache.SessionGeneration("claude", "keep"),
		"codex:other":  cache.SessionGeneration("codex", "other"),
	}

	cache.InvalidateProviders("claude", []kernel.ProviderID{"pa"})

	if got := cache.SessionGeneration("claude", "match"); got == before["claude:match"] {
		t.Fatal("matching entry must advance its generation")
	}
	if got := cache.SessionGeneration("claude", "keep"); got != before["claude:keep"] {
		t.Fatal("entry bound to another provider must not change")
	}
	if got := cache.SessionGeneration("codex", "other"); got != before["codex:other"] {
		t.Fatal("entry on another platform must not change")
	}
}

// 续期按 60 秒节流落库，过期清理可能先删掉库里的行，而缓存条目仍在有效期内：
// 这时只有缓存还指向退役的供应商，按库查询列不出它，必须按供应商让缓存失效。
func TestUnbindProvidersInvalidatesCacheOnlyBindings(t *testing.T) {
	cache, service, repo := newRetirementTestCache(t)
	bindForTest(t, cache, "claude", "s1", "pa")
	bindForTest(t, cache, "claude", "s2", "pb")
	// 绕过 Service 直接删库，模拟过期清理先于缓存删掉了行。
	if err := repo.UnbindSession("claude", "s1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := cache.GetSessionProvider("claude", "s1"); got != "pa" {
		t.Fatalf("precondition: cache should still hold pa, got %q", got)
	}

	if err := service.UnbindProviders("claude", []kernel.ProviderID{"pa"}); err != nil {
		t.Fatalf("UnbindProviders: %v", err)
	}
	if got, _ := cache.GetSessionProvider("claude", "s1"); got != "" {
		t.Fatalf("cache-only binding to a retired provider must be invalidated, got %q", got)
	}
	assertBinding(t, cache, repo, "claude", "s2", "pb")
}
