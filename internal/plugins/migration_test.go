package plugins

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	infra "portico/internal/mcpgateway/infrastructure"
	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

// 在写入 SQLite 前截取插件库，以便模拟写入前后重启。
type captureLegacy struct {
	LegacyStore
	atWrite func()
}

func (l captureLegacy) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	l.atWrite()
	return l.LegacyStore.SetEnabled(ctx, id, enabled)
}

func TestSQLiteMigrationInterruptedSwitch(t *testing.T) {
	for _, stage := range []string{"before", "after", "edited", "external"} {
		t.Run(stage, func(t *testing.T) {
			home := t.TempDir()
			db := "interrupted_" + stage
			check(t, storage.OpenConnection(storage.ConnectionConfig{Name: db, Driver: "sqlite", DSN: storage.SQLiteDSN(filepath.Join(home, "app.db"))}))
			defer storage.CloseConnection(db)
			store := infra.NewSQLiteStoreWithDBName(db)
			check(t, store.EnsureSchema())
			agg := gateway.NewAggregator(store, gateway.AggregatorOptions{})
			defer agg.Close(context.Background())
			legacy := gateway.NewService(store, agg, nil)
			srv := server("docs").Server
			srv.Enabled = true
			check(t, store.Create(t.Context(), srv))
			var snapshot string
			fresh := func() *Service {
				s := New(home, endpoint, nil)
				s.Legacy = captureLegacy{legacy, func() {
					if snapshot != "" {
						t.Fatal("restart repeated SQLite write")
					}
					snapshot = readFile(t, s.path())
				}}
				return s
			}
			s := fresh()
			cat, err := s.List()
			check(t, err)
			p := cat.Plugins[0]
			r := p.Resources[0]
			initial := readFile(t, s.path())
			_, err = s.Switch(p.ID, r.ID, false)
			check(t, err)
			if snapshot == "" {
				t.Fatal("missing write")
			}
			want := "off"
			switch stage {
			case "before":
				check(t, store.SetEnabled(t.Context(), srv.ID, true))
				want = "retry"
			case "edited":
				srv.Enabled = false
				srv.URL = "https://external.test"
				check(t, store.Update(t.Context(), *srv))
				want = "conflict"
			case "external":
				snapshot = initial
				want = "conflict"
			}
			put(t, s.path(), snapshot)
			var first string
			for range 2 {
				s = fresh()
				check(t, s.Start())
				cat, err = s.List()
				check(t, err)
				current := cat.Plugins[0].Resources[0]
				if current.ID != r.ID || current.Status["claude"] != want || current.Status["codex"] != want {
					t.Fatalf("restart status = %v, want %s", current.Status, want)
				}
				if next := readFile(t, s.path()); first != "" && next != first {
					t.Fatal("second recovery changed catalog")
				} else {
					first = next
				}
			}
			if stage == "before" {
				s.Legacy = legacy
				cat, err = s.Retry(p.ID, r.ID, "claude")
				check(t, err)
				if cat.Plugins[0].Resources[0].Status["codex"] != "off" {
					t.Fatal("retry did not update both clients")
				}
			}
		})
	}
}

func TestMigrationSkillReceiptOwnership(t *testing.T) {
	for _, scenario := range []string{"selected", "duplicate", "stale", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			s := New(t.TempDir(), endpoint, nil)
			body := skill("report").Source
			b := d.Bundle{"SKILL.md": {Data: []byte(body)}}
			first := d.Skill{Name: "report", Digest: b.Digest()}
			second := first
			second.Clients = both
			digest := b.Digest()
			switch scenario {
			case "duplicate":
				first.Clients = both
			case "stale":
				digest = d.Bundle{}.Digest()
			case "invalid":
				first.Name = "../report"
			}
			store := skills.Store{Home: s.home}
			check(t, store.Save(d.State{
				Sources:   []d.Source{{Kind: "manual", Location: "A", Skills: []d.Skill{first}}, {Kind: "manual", Location: "B", Skills: []d.Skill{second}}},
				Installed: map[string]string{"claude/report": digest}, Bundles: map[string]d.Bundle{b.Digest(): b},
			}))
			path := filepath.Join(s.home, ".claude", "skills", "report", "SKILL.md")
			put(t, path, body)
			cat, err := s.List()
			if scenario == "invalid" {
				if _, e := os.Stat(s.path()); !os.IsNotExist(e) || err == nil {
					t.Fatal("persisted invalid legacy snapshot")
				}
				return
			}
			check(t, err)
			if cat.Plugins[0].Resources[0].Written.Any() || cat.Plugins[1].Resources[0].Written.Claude != (scenario == "selected") {
				t.Fatal("incorrect attribution")
			}
			_, err = s.Remove(cat.Plugins[0].ID, "", "")
			check(t, err)
			if readFile(t, path) != body {
				t.Fatal("removed another source's skill")
			}
		})
	}
}

func TestMigrationBindingReceipt(t *testing.T) {
	for _, c := range clients {
		for _, scenario := range []string{"alias", "edited", "wrong_digest", "wrong_id", "gateway"} {
			t.Run(c+"/"+scenario, func(t *testing.T) {
				s := New(t.TempDir(), endpoint, nil)
				cat, err := s.Save("", "plugin", server("docs"))
				check(t, err)
				st, err := s.load()
				check(t, err)
				r := st.find(cat.Focus).item(cat.Plugins[0].Resources[0].ID)
				r.Aliases = map[string]string{c: "docs_old"}
				entry := s.entry(*r, c, "legacy")
				external := entry
				external.Endpoint = "https://external.test/mcp"
				external.Binding = ""
				expected, err := entry.ExpectedDigest()
				check(t, err)
				if scenario != "alias" {
					entry = external
				}
				if scenario == "gateway" {
					entry.Name = "portico"
				}
				check(t, entry.Commit("", true, func(digest string) error {
					rec := receipt{ID: r.ID, Key: c + "/docs_old", Digest: expected, Binding: "legacy", Server: st.Data[r.ID].Server}
					switch scenario {
					case "wrong_digest":
						rec.Digest = digest
					case "wrong_id":
						rec.ID = "other"
					case "gateway":
						st.Gateway = map[string]string{c: digest}
						return nil
					}
					st.Written[key(r.ID, c)] = rec
					return nil
				}))
				put(t, s.path(), legacyCatalogJSON(t, s, st, 1))
				before := readFile(t, s.path())
				original, err := entry.Digest()
				check(t, err)
				for range 2 {
					s = New(s.home, endpoint, nil)
					err = s.Start()
					switch scenario {
					case "alias":
						check(t, err)
						original = ""
					case "edited":
						check(t, err)
						cat, err = s.List()
						check(t, err)
						if cat.Plugins[0].Resources[0].Status[c] != "conflict" {
							t.Fatal("missing external edit conflict")
						}
					default:
						if err == nil || readFile(t, s.path()) != before {
							t.Fatal("accepted corrupted receipt")
						}
						if scenario == "gateway" && s.IndependentGateway(c, false) == nil {
							t.Fatal("accepted corrupted gateway receipt")
						}
					}
					if cur, err := entry.Digest(); err != nil || cur != original {
						t.Fatal("incorrect ownership cleanup")
					}
				}
			})
		}
	}
}

// 模拟 MCP 端点和授权服务器的响应，沿用真实的探测、回调、草稿和 SQLite 写入逻辑。
type draftTransport struct{}

func (draftTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	switch req.URL.Path {
	case "/mcp":
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://`+req.URL.Host+`/.well-known/oauth-protected-resource"`)
		w.WriteHeader(http.StatusUnauthorized)
	case "/.well-known/oauth-protected-resource":
		_, _ = io.WriteString(w, `{"resource":"https://`+req.URL.Host+`/mcp","authorization_servers":["https://auth.test"]}`)
	case "/.well-known/oauth-authorization-server":
		_, _ = io.WriteString(w, `{"issuer":"https://auth.test","authorization_endpoint":"https://auth.test/authorize","registration_endpoint":"https://auth.test/register","token_endpoint":"https://auth.test/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"],"token_endpoint_auth_methods_supported":["none"]}`)
	case "/register":
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"client_id":"registered","token_endpoint_auth_method":"none"}`)
	case "/token":
		_, _ = io.WriteString(w, `{"access_token":"new","token_type":"Bearer"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	res := w.Result()
	res.Request = req
	return res, nil
}

func TestSQLiteMigrationRejectsWrongOAuthDraft(t *testing.T) {
	home := t.TempDir()
	db := "oauth_" + t.Name()
	check(t, storage.OpenConnection(storage.ConnectionConfig{Name: db, Driver: "sqlite", DSN: storage.SQLiteDSN(filepath.Join(home, "app.db"))}))
	defer storage.CloseConnection(db)
	store := infra.NewSQLiteStoreWithDBName(db)
	check(t, store.EnsureSchema())
	manager := gateway.NewOAuthManager(store, gateway.OAuthManagerOptions{RedirectURL: endpoint + "/oauth/callback", Transport: draftTransport{}})
	agg := gateway.NewAggregator(store, gateway.AggregatorOptions{})
	defer agg.Close(context.Background())
	s := New(home, endpoint, nil)
	s.Legacy = gateway.NewService(store, agg, manager)
	s.OAuth = manager
	ctx := t.Context()
	old := m.McpServer{Name: "docs", Type: m.ServerTypeHTTP, URL: "https://old.test/mcp", AuthType: m.AuthTypeOAuth, OAuthClientID: "docs-client"}
	old, err := s.Legacy.Save(ctx, old)
	check(t, err)
	check(t, store.SaveOAuthCredential(ctx, m.OAuthCredential{ServerID: old.ID, AccessToken: "existing"}))
	cat, err := s.List()
	check(t, err)
	p := cat.Plugins[0]
	draft, err := s.Draft(p.ID, p.Resources[0].ID)
	check(t, err)
	before := readFile(t, s.path())
	draft.Server.URL = "https://auth.test/mcp"
	auth, err := manager.BeginDraft(ctx, *draft.Server)
	check(t, err)
	defer manager.CancelDraft(auth.Ref)
	u, err := url.Parse(auth.URL)
	check(t, err)
	callback := httptest.NewRecorder()
	manager.CallbackHandler().ServeHTTP(callback, httptest.NewRequest("GET", manager.RedirectURL()+"?code=test&state="+url.QueryEscape(u.Query().Get("state")), nil))
	if callback.Code != http.StatusOK || manager.DraftState(auth.Ref) != "authorized" {
		t.Fatal("OAuth callback failed")
	}
	draft.AuthRef = auth.Ref
	draft.Server.URL = "https://another.test/mcp"
	if _, err = s.Save(p.ID, "", draft); err == nil || err.Error() != "needs_auth" {
		t.Fatalf("mismatched reference error = %v", err)
	}
	rows, err := store.List(ctx)
	check(t, err)
	cred, err := store.GetOAuthCredential(ctx, old.ID)
	check(t, err)
	if len(rows) != 1 || rows[0].URL != old.URL || cred == nil || cred.AccessToken != "existing" || readFile(t, s.path()) != before {
		t.Fatal("mismatched draft modified the original service, credential or catalog")
	}
	draft.Server.URL = "https://auth.test/mcp"
	_, err = s.Save(p.ID, "", draft)
	check(t, err)
	cred, err = store.GetOAuthCredential(ctx, old.ID)
	check(t, err)
	if cred == nil || cred.AccessToken != "new" || manager.DraftState(auth.Ref) != "failed" {
		t.Fatal("corrected draft was not committed and consumed")
	}
}

type readOnlyLegacy struct{ LegacyStore }

func (readOnlyLegacy) SetEnabled(context.Context, int64, bool) error {
	return os.ErrPermission
}

func TestLegacyPauseFailureAndUndo(t *testing.T) {
	home := t.TempDir()
	db := "pause_" + t.Name()
	check(t, storage.OpenConnection(storage.ConnectionConfig{Name: db, Driver: "sqlite", DSN: storage.SQLiteDSN(filepath.Join(home, "app.db"))}))
	defer storage.CloseConnection(db)
	store := infra.NewSQLiteStoreWithDBName(db)
	check(t, store.EnsureSchema())
	agg := gateway.NewAggregator(store, gateway.AggregatorOptions{})
	defer agg.Close(context.Background())
	legacy := gateway.NewService(store, agg, nil)
	srv := server("docs").Server
	srv.Enabled = true
	check(t, store.Create(t.Context(), srv))
	s := New(home, endpoint, agg)
	s.Legacy = legacy
	cat, err := s.List()
	check(t, err)
	p := cat.Plugins[0]
	rid := p.Resources[0].ID
	for _, undo := range []bool{true, false} {
		s.Legacy = readOnlyLegacy{legacy}
		_, err = s.Switch(p.ID, "", false)
		check(t, err)
		s = New(home, endpoint, agg)
		s.Legacy = legacy
		check(t, s.Start())
		cat, err = s.List()
		check(t, err)
		r := cat.Plugins[0].Resources[0]
		if cat.Plugins[0].Enabled || !r.Selected || r.Issues["codex"] != "stillEnabled" || r.Status["claude"] != "failed" {
			t.Fatal("missing withdrawal failure")
		}
		if undo {
			_, err = s.Switch(p.ID, "", true)
			check(t, err)
		}
		cat, err = s.Retry(p.ID, rid, "codex")
		check(t, err)
		rows, err := legacy.List(t.Context())
		check(t, err)
		if rows[0].Enabled != undo || cat.Plugins[0].Resources[0].Issues["claude"] != "" {
			t.Fatal("retried an obsolete target or failed to clear the error")
		}
	}
}
