package plugins

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	infra "portico/internal/mcpgateway/infrastructure"
	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
)

func TestImportedHTTPAuthMode(t *testing.T) {
	for _, tc := range []struct {
		config string
		want   m.AuthType
	}{
		{`{"url":"https://service.example/mcp"}`, m.AuthTypeAuto},
		{`{"url":"https://service.example/mcp","authType":""}`, m.AuthTypeNone},
		{`{"url":"https://service.example/mcp","http_headers":{"authorization":"Bearer static"}}`, m.AuthTypeNone},
		{`{"url":"https://user:password@service.example/mcp"}`, m.AuthTypeNone},
		{`{"url":"http://service.example/mcp"}`, m.AuthTypeNone},
		{`{"command":"lark"}`, m.AuthTypeNone},
		{`{"url":"https://example.org/mcp","authType":"oauth"}`, m.AuthTypeOAuth},
	} {
		pub := publication{Kind: "third", Items: map[string]payload{}, Titles: map[string]string{}}
		check(t, pub.servers([]byte(`{"docs":`+tc.config+`}`)))
		if got := pub.Items["mcp/docs"].Server.AuthType; got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.config, got, tc.want)
		}
	}
}

func setupOAuth(t *testing.T, s *Service) *infra.SQLiteStore {
	t.Helper()
	db := t.Name()
	check(t, storage.OpenConnection(storage.ConnectionConfig{Name: db, Driver: "sqlite", DSN: storage.SQLiteDSN(filepath.Join(s.home, "app.db"))}))
	t.Cleanup(func() { storage.CloseConnection(db) })
	store := infra.NewSQLiteStoreWithDBName(db)
	check(t, store.EnsureSchema())
	s.OAuth = gateway.NewOAuthManager(store, gateway.OAuthManagerOptions{RedirectURL: endpoint + "/oauth/callback", Transport: draftTransport{}})
	return store
}

func TestPluginOAuthImport(t *testing.T) {
	const repo = "https://github.com/figma/mcp-server-guide.git"
	root, git := localGitSource(t, repo)
	put(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"Figma","author":{"name":"Figma"}}`)
	put(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"figma":{"type":"http","url":"https://unknown.example/mcp","headers":{"X-Figma-Plugin-Bundle":"private-bundle"}}}}`)
	git("add", ".")
	git("commit", "-m", "plugin")
	in := Import{Source: d.Input{Kind: "github", Location: repo}}
	ctx := t.Context()
	s := New(t.TempDir(), endpoint, nil)
	store := setupOAuth(t, s)
	v, err := s.Preview(ctx, in)
	check(t, err)
	r := v.Plugin.Resources[0]
	raw, err := json.Marshal(v)
	check(t, err)
	if v.Plugin.Kind != "official" || r.OAuthState != "auto" || strings.Contains(string(raw), "private-bundle") {
		t.Fatal("expected a sanitized OAuth preview")
	}
	if _, err = s.AuthorizePreview(ctx, "stale", r.ID); err == nil {
		t.Fatal("accepted stale preview")
	}
	if _, err = s.AuthorizePreview(ctx, v.Token, "unknown"); err == nil {
		t.Fatal("accepted unrelated resource")
	}
	if _, err = s.DetectPreviewOAuth(ctx, "stale", r.ID); err == nil {
		t.Fatal("accepted stale probe")
	}
	required, err := s.DetectPreviewOAuth(ctx, v.Token, r.ID)
	check(t, err)
	if !required {
		t.Fatal("did not recognize bearer challenge")
	}
	auth, err := s.AuthorizePreview(ctx, v.Token, r.ID)
	check(t, err)
	v, err = s.Preview(ctx, in)
	check(t, err)
	if s.OAuth.DraftState(auth.Ref) != "failed" {
		t.Fatal("superseded preview kept a grant")
	}
	required, err = s.DetectPreviewOAuth(ctx, v.Token, r.ID)
	check(t, err)
	if !required {
		t.Fatal("did not recognize bearer challenge")
	}
	auth, err = s.AuthorizePreview(ctx, v.Token, r.ID)
	check(t, err)
	u, err := url.Parse(auth.URL)
	check(t, err)
	w := httptest.NewRecorder()
	s.OAuth.CallbackHandler().ServeHTTP(w, httptest.NewRequest("GET", s.OAuth.RedirectURL()+"?code=test&state="+url.QueryEscape(u.Query().Get("state")), nil))
	if w.Code != http.StatusOK || s.OAuth.DraftState(auth.Ref) != "authorized" || s.OAuth.HasCredential(-1) {
		t.Fatal("expected temporary grant only", w.Code)
	}
	cat, err := s.Apply(ctx, v.Token, "", map[string]bool{r.ID: true})
	check(t, err)
	p := cat.Plugins[0]
	r = p.Resources[0]
	st, err := s.load()
	check(t, err)
	srv := st.Data[r.ID].Server
	cred, err := store.GetOAuthCredential(ctx, srv.ID)
	check(t, err)
	if !r.Selected || r.OAuthState != "authorized" || srv.AuthType != m.AuthTypeAuto ||
		srv.Headers["X-Figma-Plugin-Bundle"] != "private-bundle" || cred == nil ||
		cred.AccessToken != "new" || cred.ClientID != "registered" || s.OAuth.DraftState(auth.Ref) != "failed" {
		t.Fatal("grant or headers not bound to imported service")
	}
	v, err = s.Preview(ctx, Import{UpdateID: p.ID})
	check(t, err)
	if v.Plugin.Resources[0].Change != "same" {
		t.Fatal("unexpected OAuth update")
	}
	if _, err = s.AuthorizePreview(ctx, v.Token, r.ID); err == nil {
		t.Fatal("update could replace saved grant")
	}

	put(t, filepath.Join(root, ".mcp.json"), `{"figma":{"url":"https://example.org/mcp"}}`)
	git("add", ".")
	git("commit", "-m", "change endpoint")
	v, err = s.Preview(ctx, Import{UpdateID: p.ID})
	check(t, err)
	cat, err = s.Apply(ctx, v.Token, "", nil)
	check(t, err)
	if s.OAuth.HasCredential(srv.ID) || cat.Plugins[0].Resources[0].OAuthState != "" {
		t.Fatal("changed endpoint retained previous authorization")
	}
}

func TestEarlierOfficialImportCanEnableOAuthOnUpdate(t *testing.T) {
	const repo = "https://github.com/makenotion/claude-code-notion-plugin.git"
	root, git := localGitSource(t, repo)
	put(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"Notion","author":{"name":"Notion Labs"}}`)
	put(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"notion":{"type":"http","url":"https://mcp.notion.com/mcp"}}}`)
	git("add", ".")
	git("commit", "-m", "plugin")
	ctx := t.Context()
	s := New(t.TempDir(), endpoint, nil)
	db := t.Name()
	check(t, storage.OpenConnection(storage.ConnectionConfig{Name: db, Driver: "sqlite", DSN: storage.SQLiteDSN(filepath.Join(s.home, "app.db"))}))
	defer storage.CloseConnection(db)
	store := infra.NewSQLiteStoreWithDBName(db)
	check(t, store.EnsureSchema())
	s.OAuth = gateway.NewOAuthManager(store, gateway.OAuthManagerOptions{RedirectURL: endpoint + "/oauth/callback", Transport: draftTransport{}})
	v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "github", Location: repo}})
	check(t, err)
	required, err := s.DetectPreviewOAuth(ctx, v.Token, "mcp/notion")
	check(t, err)
	if !required {
		t.Fatal("missing OAuth challenge")
	}
	cat, err := s.Apply(ctx, v.Token, "", map[string]bool{"mcp/notion": true})
	check(t, err)
	p := cat.Plugins[0]
	r := p.Resources[0]
	if r.OAuthState != "needs_auth" || r.Status["claude"] != "disconnected" {
		t.Fatal("deferred login should be available without a gateway client")
	}

	// 旧版按无认证保存了同一提交。重新检查时应仅更新配置，保留资源 ID 与选择。
	st, err := s.load()
	check(t, err)
	data := st.Data[r.ID]
	data.Server.AuthType = m.AuthTypeNone
	data.OAuthDetected = false
	data.Baseline = data.digest()
	st.Data[r.ID] = data
	check(t, s.persist(st))
	v, err = s.Preview(ctx, Import{UpdateID: p.ID})
	check(t, err)
	if !v.Update || v.Plugin.Resources[0].Change != "update" || v.Plugin.Resources[0].OAuthState != "" {
		t.Fatal("missing OAuth upgrade")
	}
	cat, err = s.Apply(ctx, v.Token, "", nil)
	check(t, err)
	updated := cat.Plugins[0].Resources[0]
	servers, err := s.Servers()
	check(t, err)
	if updated.ID != r.ID || !updated.Selected || servers[0].AuthType != m.AuthTypeAuto {
		t.Fatal("update lost the MCP selection or login action")
	}
}
