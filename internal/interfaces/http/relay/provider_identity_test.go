package relay

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	routingapp "portico/internal/routing/application"
	routingdomain "portico/internal/routing/domain"
	routinginfra "portico/internal/routing/infrastructure"
	sessionapp "portico/internal/sessions/application"
	sessioninfra "portico/internal/sessions/infrastructure"
	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

// keyRecordingUpstream 记录每次请求携带的 API Key，用来分辨请求落到了哪个供应商。
type keyRecordingUpstream struct {
	*httptest.Server
	mu   sync.Mutex
	keys []string
}

func newKeyRecordingUpstream(t *testing.T) *keyRecordingUpstream {
	t.Helper()
	upstream := &keyRecordingUpstream{}
	upstream.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream.mu.Lock()
		upstream.keys = append(upstream.keys, r.Header.Get("X-Api-Key"))
		upstream.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

func (u *keyRecordingUpstream) lastKey() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.keys) == 0 {
		return ""
	}
	return u.keys[len(u.keys)-1]
}

// 改名后绑定保持：会话绑定的是标识，供应商改名后请求仍落到原上游，不解绑也不重绑。
func TestRouteKeepsSessionBindingAfterProviderRename(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := newKeyRecordingUpstream(t)
	sessionRepo := &relaySessionRepoStub{bindings: map[string]kernel.ProviderID{"claude:s": "p1"}}
	sessionService := sessionapp.NewService(sessionRepo)
	server := &Server{sessionService: sessionService, sessionCache: sessioninfra.NewCache(sessionService)}
	profile := routingdomain.RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("p2"),
		Providers: []routingdomain.Provider{
			{ID: "p1", Name: "alpha renamed", APIURL: upstream.URL, APIKey: "key-p1", Position: 1},
			{ID: "p2", Name: "alpha", APIURL: upstream.URL, APIKey: "key-p2", Position: 2},
		},
	}

	ok, err := server.routeToManualProvider(newClaudeRelayContext(profile, "s"))
	if err != nil || !ok {
		t.Fatalf("route: ok=%v err=%v", ok, err)
	}
	if got := upstream.lastKey(); got != "key-p1" {
		t.Fatalf("renamed provider must keep serving its sessions, request used %q", got)
	}
	if sessionRepo.unbindCalls != 0 || sessionRepo.bindCalls != 0 {
		t.Fatalf("rename must not touch the binding: unbind=%d bind=%d", sessionRepo.unbindCalls, sessionRepo.bindCalls)
	}
	if got := sessionRepo.bindings["claude:s"]; got != "p1" {
		t.Fatalf("binding = %q, want p1", got)
	}
}

// 删除后同名重建：新供应商得到新标识，旧会话不会走到新上游，而是解绑后回退默认供应商。
func TestRouteDoesNotInheritBindingOfRecreatedProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := newKeyRecordingUpstream(t)
	sessionRepo := &relaySessionRepoStub{bindings: map[string]kernel.ProviderID{"claude:s": "alpha-old"}}
	sessionService := sessionapp.NewService(sessionRepo)
	server := &Server{sessionService: sessionService, sessionCache: sessioninfra.NewCache(sessionService)}
	profile := routingdomain.RouteProfile{
		Platform:          kernel.PlatformClaude,
		DefaultProviderID: idPtr("default"),
		Providers: []routingdomain.Provider{
			{ID: "alpha-new", Name: "alpha", APIURL: upstream.URL, APIKey: "key-recreated", Position: 1},
			{ID: "default", Name: "default", APIURL: upstream.URL, APIKey: "key-default", Position: 2},
		},
	}

	ok, err := server.routeToManualProvider(newClaudeRelayContext(profile, "s"))
	if err != nil || !ok {
		t.Fatalf("route: ok=%v err=%v", ok, err)
	}
	if got := upstream.lastKey(); got != "key-default" {
		t.Fatalf("old session must fall back to the default provider, request used %q", got)
	}
	if sessionRepo.unbindCalls != 1 {
		t.Fatalf("stale binding must be cleared once, got %d", sessionRepo.unbindCalls)
	}
	if got := sessionRepo.bindings["claude:s"]; got != "default" {
		t.Fatalf("binding = %q, want default", got)
	}
}

// identityHarness 按组合根的方式装配真实的 routing 存储与会话仓储/缓存，
// 各自使用隔离的具名连接。
type identityHarness struct {
	routing  *routingapp.Service
	sessions *sessionapp.Service
	repo     *sessioninfra.SQLiteRepository
	server   *Server
}

func newIdentityHarness(t *testing.T) *identityHarness {
	t.Helper()
	dir := t.TempDir()
	routingDB := "relay_identity_app_" + t.Name()
	sessionDB := "relay_identity_session_" + t.Name()
	for name, file := range map[string]string{routingDB: "app.db", sessionDB: "session.db"} {
		if err := storage.OpenConnection(storage.ConnectionConfig{Name: name, Driver: "sqlite", DSN: filepath.Join(dir, file)}); err != nil {
			t.Fatalf("open %s: %v", file, err)
		}
		t.Cleanup(func() { _ = storage.CloseConnection(name) })
	}
	store := routinginfra.NewSQLiteStoreWithDBName(routingDB)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("routing schema: %v", err)
	}
	repo := sessioninfra.NewSQLiteRepository(sessionDB)
	if err := repo.EnsureSchema(); err != nil {
		t.Fatalf("session schema: %v", err)
	}
	routingService := routingapp.NewService(store)
	sessionService := sessionapp.NewService(repo)
	routingService.RegisterProviderLifecycleSink(sessionService)
	return &identityHarness{
		routing:  routingService,
		sessions: sessionService,
		repo:     repo,
		server: &Server{
			routingService: routingService,
			sessionService: sessionService,
			sessionCache:   sessioninfra.NewCache(sessionService),
		},
	}
}

func (h *identityHarness) route(t *testing.T, sessionID string) {
	t.Helper()
	profile, err := h.routing.GetProfile(context.Background(), "claude")
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}
	ok, err := h.server.routeToManualProvider(newClaudeRelayContext(profile, sessionID))
	if err != nil || !ok {
		t.Fatalf("route: ok=%v err=%v", ok, err)
	}
}

func (h *identityHarness) binding(t *testing.T, sessionID string) kernel.ProviderID {
	t.Helper()
	cached, _, err := h.server.sessionCache.GetSessionProviderSnapshot("claude", sessionID)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := h.repo.GetSessionProvider("claude", sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if cached != stored {
		t.Fatalf("cache %q and database %q disagree", cached, stored)
	}
	return stored
}

func snapshotProfiles(claude routingdomain.RouteProfile) []routingdomain.RouteProfile {
	return []routingdomain.RouteProfile{
		claude,
		{Platform: kernel.PlatformCodex},
		{Platform: kernel.PlatformGemini},
	}
}

// 恢复快照后不误路由：快照用同名但不同标识的供应商替换了本机供应商时，旧会话的
// 绑定立即被解除，之后的请求走快照里的默认供应商并重新绑定；同一标识只是改名时绑定保留。
func TestRestoreSnapshotDoesNotMisrouteBoundSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := newKeyRecordingUpstream(t)

	t.Run("same name, different id", func(t *testing.T) {
		h := newIdentityHarness(t)
		saved, err := h.routing.SaveProfile(context.Background(), routingdomain.RouteProfile{
			Platform:  kernel.PlatformClaude,
			Providers: []routingdomain.Provider{{Name: "alpha", APIURL: upstream.URL, APIKey: "key-local", Position: 1}},
		})
		if err != nil {
			t.Fatalf("save local profile: %v", err)
		}
		localID := saved.Providers[0].ID
		saved.DefaultProviderID = &localID
		if _, err := h.routing.SaveProfile(context.Background(), saved); err != nil {
			t.Fatalf("set default: %v", err)
		}
		h.route(t, "s")
		if got := h.binding(t, "s"); got != localID {
			t.Fatalf("session bound to %q, want %q", got, localID)
		}

		remoteID := kernel.ProviderID("remote-alpha")
		err = h.routing.ReplaceAll(context.Background(), routingdomain.DefaultAppPreferences(), snapshotProfiles(routingdomain.RouteProfile{
			Platform:          kernel.PlatformClaude,
			DefaultProviderID: &remoteID,
			Providers:         []routingdomain.Provider{{ID: remoteID, Name: "alpha", APIURL: upstream.URL, APIKey: "key-remote", Position: 1}},
		})...)
		if err != nil {
			t.Fatalf("restore snapshot: %v", err)
		}
		if got := h.binding(t, "s"); got != "" {
			t.Fatalf("restore must clear bindings to replaced providers, still bound to %q", got)
		}
		h.route(t, "s")
		if got := upstream.lastKey(); got != "key-remote" {
			t.Fatalf("request after restore used %q", got)
		}
		if got := h.binding(t, "s"); got != remoteID {
			t.Fatalf("session rebound to %q, want %q", got, remoteID)
		}
	})

	t.Run("same id, renamed", func(t *testing.T) {
		h := newIdentityHarness(t)
		saved, err := h.routing.SaveProfile(context.Background(), routingdomain.RouteProfile{
			Platform: kernel.PlatformClaude,
			Providers: []routingdomain.Provider{
				{Name: "alpha", APIURL: upstream.URL, APIKey: "key-alpha", Position: 1},
				{Name: "beta", APIURL: upstream.URL, APIKey: "key-beta", Position: 2},
			},
		})
		if err != nil {
			t.Fatalf("save local profile: %v", err)
		}
		alphaID, betaID := saved.Providers[0].ID, saved.Providers[1].ID
		saved.DefaultProviderID = &alphaID
		if _, err := h.routing.SaveProfile(context.Background(), saved); err != nil {
			t.Fatalf("set default: %v", err)
		}
		h.route(t, "s")

		// 快照里同一标识改了名，默认供应商换成了 beta：会话应继续粘在 alpha 上。
		restored := saved
		restored.Providers = append([]routingdomain.Provider(nil), saved.Providers...)
		restored.Providers[0].Name = "alpha renamed"
		restored.DefaultProviderID = &betaID
		if err := h.routing.ReplaceAll(context.Background(), routingdomain.DefaultAppPreferences(), snapshotProfiles(restored)...); err != nil {
			t.Fatalf("restore snapshot: %v", err)
		}
		if got := h.binding(t, "s"); got != alphaID {
			t.Fatalf("rename in snapshot must keep the binding, got %q", got)
		}
		h.route(t, "s")
		if got := upstream.lastKey(); got != "key-alpha" {
			t.Fatalf("bound session must stay on the renamed provider, request used %q", got)
		}
	})
}

// 启动对账：指向已删除或已归档供应商的绑定在开始接收请求前解除；
// 读不到某个平台配置时保留该平台的绑定。
func TestReconcileSessionBindingsOnStart(t *testing.T) {
	sessionRepo := &relaySessionRepoStub{bindings: map[string]kernel.ProviderID{
		"claude:live":     "p-live",
		"claude:deleted":  "p-deleted",
		"claude:archived": "p-archived",
		"codex:kept":      "c-unknown",
	}}
	sessionService := sessionapp.NewService(sessionRepo)
	routingService := routingapp.NewService(&failingCodexRoutingRepo{relayRoutingRepoStub: relayRoutingRepoStub{
		profiles: map[kernel.Platform]routingdomain.RouteProfile{
			kernel.PlatformClaude: {Platform: kernel.PlatformClaude, Providers: []routingdomain.Provider{
				{ID: "p-live", Name: "live", Position: 1},
				{ID: "p-archived", Name: "archived", Position: 2, Archived: true},
			}},
		},
	}})
	server := &Server{routingService: routingService, sessionService: sessionService}

	server.reconcileSessionBindings()

	for key, want := range map[string]kernel.ProviderID{
		"claude:live": "p-live", "claude:deleted": "", "claude:archived": "", "codex:kept": "c-unknown",
	} {
		if got := sessionRepo.bindings[key]; got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}

type failingCodexRoutingRepo struct {
	relayRoutingRepoStub
}

func (r *failingCodexRoutingRepo) GetProfile(ctx context.Context, platform kernel.Platform) (routingdomain.RouteProfile, error) {
	if platform == kernel.PlatformCodex {
		return routingdomain.RouteProfile{}, errors.New("disk unavailable")
	}
	return r.relayRoutingRepoStub.GetProfile(ctx, platform)
}

// 新会话的首个请求仍在途时，它的供应商被删除：退役通知发出时这条绑定还没落库，
// 请求随后成功也不能把会话绑到已删除的供应商上。
func TestInFlightFirstRequestDoesNotBindRetiredProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)
	entered := make(chan struct{})
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(upstream.Close)

	h := newIdentityHarness(t)
	ctx := context.Background()
	saved, err := h.routing.SaveProfile(ctx, routingdomain.RouteProfile{
		Platform: kernel.PlatformClaude,
		Providers: []routingdomain.Provider{
			{Name: "doomed", APIURL: upstream.URL, APIKey: "key-doomed", Position: 1},
			{Name: "survivor", APIURL: upstream.URL, APIKey: "key-survivor", Position: 2},
		},
	})
	if err != nil {
		t.Fatalf("save profile: %v", err)
	}
	doomedID, survivorID := saved.Providers[0].ID, saved.Providers[1].ID
	saved.DefaultProviderID = &doomedID
	if _, err := h.routing.SaveProfile(ctx, saved); err != nil {
		t.Fatalf("set default: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.route(t, "fresh")
	}()
	<-entered

	// 请求已按旧配置选中 doomed 并在途：删除 doomed，默认改为 survivor。
	current, err := h.routing.GetProfile(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	current.Providers = current.Providers[1:]
	current.DefaultProviderID = &survivorID
	if _, err := h.routing.SaveProfile(ctx, current); err != nil {
		t.Fatalf("delete provider: %v", err)
	}
	close(release)
	<-done

	if got := h.binding(t, "fresh"); got != "" {
		t.Fatalf("session must not stay bound to the deleted provider, got %q", got)
	}
}
