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

// 请求在供应商退役前发出，返回时携带的 generation 已过期。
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

// 续期写入受节流限制，数据库中的绑定可能先于缓存过期。
func TestUnbindProvidersInvalidatesCacheOnlyBindings(t *testing.T) {
	cache, service, repo := newRetirementTestCache(t)
	bindForTest(t, cache, "claude", "s1", "pa")
	bindForTest(t, cache, "claude", "s2", "pb")
	// 直接删除绑定行，保留仍有效的缓存条目。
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
