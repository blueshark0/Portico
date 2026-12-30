package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
)

type clientTransport struct {
	mode string
}

func (tr *clientTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch {
	case tr.mode == "timeout":
		return nil, context.DeadlineExceeded
	case req.URL.Path == "/register":
		var data struct {
			Name string `json:"client_name"`
		}
		if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
			return nil, err
		}
		if data.Name != "Test Desktop" {
			w := httptest.NewRecorder()
			w.WriteHeader(http.StatusForbidden)
			w.WriteString("sensitive-body")
			return w.Result(), nil
		}
	}
	return draftTransport{}.RoundTrip(req)
}

func TestPluginOAuthErrorsAndClientSettings(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	const rid = "mcp/docs"
	put(t, filepath.Join(root, ".mcp.json"), `{"docs":{"url":"https://example.org/mcp","headers":{"X-Info":"private-header"}}}`)
	s := New(t.TempDir(), endpoint, nil)
	store := setupOAuth(t, s)
	tr := &clientTransport{mode: "timeout"}
	s.OAuth = gateway.NewOAuthManager(store, gateway.OAuthManagerOptions{RedirectURL: endpoint + "/oauth/callback", Transport: tr})
	v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	if ok, err := s.DetectPreviewOAuth(ctx, v.Token, rid); ok || err == nil || err.Error() != "oauthTimeout" {
		t.Fatal(ok, err)
	}
	tr.mode = ""
	ok, err := s.DetectPreviewOAuth(ctx, v.Token, rid)
	check(t, err)
	if !ok || v.Plugin.Resources[0].OAuthClient == nil {
		t.Fatal("retry did not detect OAuth")
	}
	if _, err := s.AuthorizePreview(ctx, v.Token, rid); err == nil || err.Error() != "oauthRegistration · HTTP 403" {
		t.Fatal(err)
	}
	if _, err := s.SetPreviewOAuthClient("stale", rid, OAuthClient{}, "", false); err == nil {
		t.Fatal("accepted expired settings")
	}
	if _, err := s.SetPreviewOAuthClient(v.Token, rid, OAuthClient{}, "private", false); err == nil {
		t.Fatal("secret without id")
	}
	client, err := s.SetPreviewOAuthClient(v.Token, rid, OAuthClient{Name: " Test Desktop "}, "", false)
	check(t, err)
	if client.Name != "Test Desktop" {
		t.Fatal(client)
	}
	auth, err := s.AuthorizePreview(ctx, v.Token, rid)
	check(t, err)
	client, err = s.SetPreviewOAuthClient(v.Token, rid, OAuthClient{ClientID: "pre-registered"}, "private-key", false)
	check(t, err)
	if !client.HasSecret || s.OAuth.DraftState(auth.Ref) != "failed" {
		t.Fatal("draft from previous client was not discarded")
	}
	auth, err = s.AuthorizePreview(ctx, v.Token, rid)
	check(t, err)
	u, err := url.Parse(auth.URL)
	check(t, err)
	if u.Query().Get("client_id") != "pre-registered" {
		t.Fatal("unexpected registration")
	}
	w := httptest.NewRecorder()
	s.OAuth.CallbackHandler().ServeHTTP(w, httptest.NewRequest("GET", s.OAuth.RedirectURL()+"?code=test&state="+url.QueryEscape(u.Query().Get("state")), nil))
	if w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	cat, err := s.Apply(ctx, v.Token, "docs", map[string]bool{rid: true})
	check(t, err)
	p := cat.Plugins[0]
	r := p.Resources[0]
	old := *r.OAuthClient
	if !old.HasSecret || !s.OAuth.HasCredential(old.ServerID) || r.OAuthState != "authorized" {
		t.Fatal("missing saved grant")
	}
	raw, err := json.Marshal(cat)
	check(t, err)
	if strings.Contains(string(raw), "private-") {
		t.Fatal("secret leaked")
	}
	cat, err = s.SaveOAuthClient(p.ID, r.ID, old, "", false)
	check(t, err)
	if cat.Plugins[0].Resources[0].OAuthClient.ServerID != old.ServerID || !s.OAuth.HasCredential(old.ServerID) {
		t.Fatal("no-op reset the credential")
	}
	updated := old
	updated.ClientID = ""
	cat, err = s.SaveOAuthClient(p.ID, r.ID, updated, "", false)
	check(t, err)
	next := cat.Plugins[0].Resources[0]
	if next.OAuthClient.HasSecret || next.OAuthClient.ServerID == old.ServerID || s.OAuth.HasCredential(old.ServerID) {
		t.Fatal("stale client identity")
	}
	if _, err = s.SaveOAuthClient(p.ID, r.ID, old, "", false); err == nil {
		t.Fatal("accepted stale client")
	}
	if _, err = s.AuthorizeSaved(ctx, p.ID, r.ID); err == nil || err.Error() != "oauthRegistration · HTTP 403" {
		t.Fatal(err)
	}
	updated = *next.OAuthClient
	updated.Name = "Test Desktop"
	cat, err = s.SaveOAuthClient(p.ID, r.ID, updated, "", false)
	check(t, err)
	link, err := s.AuthorizeSaved(ctx, p.ID, r.ID)
	check(t, err)
	if link == "" {
		t.Fatal("missing link")
	}
	s.OAuth.Forget(cat.Plugins[0].Resources[0].OAuthClient.ServerID)
}

func TestSourceOAuthOverrideUpdate(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	s := New(t.TempDir(), endpoint, nil)
	setupOAuth(t, s)
	write := func(host, version string) {
		put(t, filepath.Join(root, ".mcp.json"), `{"docs":{"url":"https://`+host+`/mcp","headers":{"X-Version":"`+version+`"}}}`)
	}
	write("example.org", "1")
	v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	cat, err := s.Apply(ctx, v.Token, "docs", map[string]bool{"mcp/docs": true})
	check(t, err)
	p := cat.Plugins[0]
	r := p.Resources[0]
	client := *r.OAuthClient
	client.Name = "Desktop"
	client.ClientID = "id"
	cat, err = s.SaveOAuthClient(p.ID, r.ID, client, "private", false)
	check(t, err)
	client = *cat.Plugins[0].Resources[0].OAuthClient
	for _, tc := range []struct {
		host, version, change string
		keep                  bool
	}{
		{"example.org", "1", "same", true},
		{"example.org", "2", "update", true},
		{"changed.example", "2", "update", false},
	} {
		write(tc.host, tc.version)
		v, err = s.Preview(ctx, Import{UpdateID: p.ID})
		check(t, err)
		if got := v.Plugin.Resources[0].Change; got != tc.change {
			t.Fatal(got)
		}
		cat, err = s.Apply(ctx, v.Token, "", nil)
		check(t, err)
		st, err := s.load()
		check(t, err)
		data := st.Data[r.ID]
		srv := data.effectiveServer()
		if data.digest() != data.Baseline || srv.Headers["X-Version"] != tc.version || srv.AuthType != m.AuthTypeAuto {
			t.Fatal("source changed")
		}
		if (srv.ID == client.ServerID) != tc.keep || (srv.OAuthClientSecret == "private") != tc.keep || cat.Plugins[0].Resources[0].OAuthClient.HasSecret != tc.keep {
			t.Fatal("incorrect override carry over")
		}
	}
}

func TestOAuthStatusAfterSwitch(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	store := setupOAuth(t, s)
	ctx := t.Context()
	s.agg = gateway.NewAggregator(store, gateway.AggregatorOptions{Connector: func(context.Context, m.McpServer) (gateway.UpstreamSession, error) {
		return nil, gateway.ErrAuthorizationRequired
	}})
	defer s.agg.Close(context.Background())
	v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "config"}, Config: `{"mcpServers":{"docs":{"url":"https://example.org/mcp"}}}`})
	check(t, err)
	cat, err := s.Apply(ctx, v.Token, "docs", map[string]bool{"mcp/docs": true})
	check(t, err)
	p := cat.Plugins[0]
	r := p.Resources[0]
	if r.CheckingServer == 0 || r.OAuthState != "" {
		t.Fatal("missing pending connection")
	}
	check(t, s.agg.Sync(ctx))
	deadline := time.Now().Add(2 * time.Second)
	for s.agg.SharedStatus(r.CheckingServer, "") != "needs_auth" {
		if time.Now().After(deadline) {
			t.Fatal("missing OAuth challenge")
		}
		time.Sleep(time.Millisecond)
	}
	cat, err = s.List()
	check(t, err)
	r = cat.Plugins[0].Resources[0]
	if r.CheckingServer != 0 || r.OAuthState != "needs_auth" || r.Status["claude"] != "disconnected" {
		t.Fatal("missing authorization prompt")
	}
	cat, err = s.Switch(p.ID, r.ID, false)
	check(t, err)
	if cat.Plugins[0].Resources[0].CheckingServer != 0 {
		t.Fatal("polling disabled server")
	}
}
