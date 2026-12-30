package plugins

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
)

func importForSettings(t *testing.T, s *Service, raw string) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	file := filepath.Join(root, ".mcp.json")
	put(t, file, raw)
	v, err := s.Preview(t.Context(), Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	cat, err := s.Apply(t.Context(), v.Token, "example", nil)
	check(t, err)
	return cat.Focus, cat.Plugins[0].Resources[0].ID, file
}

func TestSourceArgsFollowUpdates(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	initial := `{"chrome":{"command":"npx","args":["chrome-devtools-mcp@1.17.0"]}}`
	id, rid, file := importForSettings(t, s, initial)
	in, err := s.ServerSettings(id, rid)
	check(t, err)
	in.Local = ServerOverride{ArgsMode: "append", Args: []string{"--autoConnect", "--userDataDir=/tmp/my profile"}, Timeout: 60}
	cat, err := s.SaveSettings(id, rid, in)
	check(t, err)
	if !cat.Plugins[0].Resources[0].Customized || cat.Plugins[0].Enabled {
		t.Fatal("unexpected state")
	}
	if _, err := s.SaveSettings(id, rid, in); err == nil {
		t.Fatal("accepted stale edit")
	}
	s = New(s.home, endpoint, nil)
	put(t, file, strings.Replace(initial, "1.17.0", "1.18.0", 1))
	v, err := s.Preview(t.Context(), Import{UpdateID: id})
	check(t, err)
	if r := v.Plugin.Resources[0]; r.Change != "update" || r.OverrideNotice != "overrideKept" {
		t.Fatal(r)
	}
	_, err = s.Apply(t.Context(), v.Token, "", nil)
	check(t, err)
	verify := func(args []string, timeout int) {
		t.Helper()
		st, err := s.load()
		check(t, err)
		v := st.Data[rid]
		a := v.effectiveServer()
		if a.TimeoutSec != timeout || !slices.Equal(a.Args, args) || v.digest() != v.Baseline || len(v.Server.Args) != 1 {
			t.Fatal("unexpected effective server", a)
		}
	}
	verify([]string{"chrome-devtools-mcp@1.18.0", "--autoConnect", "--userDataDir=/tmp/my profile"}, 60)
	in, err = s.ServerSettings(id, rid)
	check(t, err)
	in.ConfirmTarget = true
	in.Local = ServerOverride{ArgsMode: "replace", Target: "local", Args: []string{"--token", "private-arg", "a b"}, Entries: []SettingEntry{{Key: "ACCESS", Value: "private-env"}}}
	_, err = s.SaveSettings(id, rid, in)
	check(t, err)
	in, err = s.ServerSettings(id, rid)
	check(t, err)
	raw, _ := json.Marshal(in)
	if strings.Contains(string(raw), "private-") {
		t.Fatal("credentials in settings")
	}
	in.Local.Timeout = 12
	_, err = s.SaveSettings(id, rid, in)
	check(t, err)
	verify([]string{"--token", "private-arg", "a b"}, 12)
	in, err = s.ServerSettings(id, rid)
	check(t, err)
	in.Local = ServerOverride{}
	cat, err = s.SaveSettings(id, rid, in)
	check(t, err)
	if cat.Plugins[0].Resources[0].Customized {
		t.Fatal("reset")
	}
	verify([]string{"chrome-devtools-mcp@1.18.0"}, 30)
}

func TestSourceHeadersAndOAuth(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	setupOAuth(t, s)
	initial := `{"docs":{"url":"https://example.org/mcp","headers":{"X-Old":"private-old","X-Base":"private-base"}}}`
	id, rid, file := importForSettings(t, s, initial)
	in, err := s.ServerSettings(id, rid)
	check(t, err)
	for _, bad := range []ServerOverride{
		{Target: "file:///tmp"}, {Timeout: 301}, {ArgsMode: "append"}, {Auth: "invalid"},
		{Entries: []SettingEntry{{Key: "API", Keep: true}}}, {Entries: []SettingEntry{{Key: "API"}, {Key: "api"}}},
		{Entries: []SettingEntry{{Key: "API", Value: "\nleak"}}}, {Auth: "oauth", Entries: []SettingEntry{{Key: "Authorization", Value: "token"}}},
	} {
		in.Local = bad
		if _, err := s.SaveSettings(id, rid, in); err == nil {
			t.Fatal("accepted invalid settings", bad)
		}
	}
	in.Local = ServerOverride{Auth: "none", Entries: []SettingEntry{{Key: "x-old", Remove: true}, {Key: "X-Base", Value: "private-override"}, {Key: "Authorization", Value: "private-key"}}}
	_, err = s.SaveSettings(id, rid, in)
	check(t, err)
	in, err = s.ServerSettings(id, rid)
	check(t, err)
	raw, _ := json.Marshal(in)
	if strings.Contains(string(raw), "private-") {
		t.Fatal("sent header values")
	}
	in.Local.Timeout = 48
	_, err = s.SaveSettings(id, rid, in)
	check(t, err)
	put(t, file, strings.Replace(initial, "example.org", "new.example.org", 1))
	v, err := s.Preview(t.Context(), Import{UpdateID: id})
	check(t, err)
	if v.Plugin.Resources[0].OverrideNotice != "overrideConfirm" {
		t.Fatal("missing warning")
	}
	if _, err = s.Apply(t.Context(), v.Token, "", nil); err == nil {
		t.Fatal("credential transfer without confirmation")
	}
	_, err = s.Apply(t.Context(), v.Token, "", map[string]bool{rid: true})
	check(t, err)
	st, err := s.load()
	check(t, err)
	srv := st.Data[rid].effectiveServer()
	if len(srv.Headers) != 2 || srv.Headers["X-Base"] != "private-override" || srv.Headers["Authorization"] != "private-key" || srv.AuthType != "" || srv.TimeoutSec != 48 || srv.URL != "https://new.example.org/mcp" {
		t.Fatal("header merge")
	}
	in, err = s.ServerSettings(id, rid)
	check(t, err)
	in.Local = ServerOverride{Target: "https://example.org/mcp/oauth", Auth: "oauth"}
	if _, err = s.SaveSettings(id, rid, in); err == nil || err.Error() != "confirmTarget" {
		t.Fatal("missing endpoint confirmation")
	}
	in.ConfirmTarget = true
	cat, err := s.SaveSettings(id, rid, in)
	check(t, err)
	r := cat.Plugins[0].Resources[0]
	if r.OAuthState != "needs_auth" || r.OAuthClient == nil || r.OAuthClient.ServerID == srv.ID || r.Endpoint != "https://example.org" {
		t.Fatal(r)
	}
	client := *r.OAuthClient
	client.ClientID = "id"
	_, err = s.SaveOAuthClient(id, rid, client, "private-client", false)
	check(t, err)
	in, err = s.ServerSettings(id, rid)
	check(t, err)
	if !in.HasClient {
		t.Fatal("client override lost")
	}
	in.Local = ServerOverride{}
	in.ResetClient = true
	in.ConfirmTarget = true
	cat, err = s.SaveSettings(id, rid, in)
	check(t, err)
	r = cat.Plugins[0].Resources[0]
	if r.Customized || r.OAuthClient.HasSecret || r.Endpoint != "https://new.example.org" {
		t.Fatal(r)
	}
}

func TestSettingsProbeUsesDraftWithoutSaving(t *testing.T) {
	upstream := mcp.NewServer(&mcp.Implementation{Name: "demo", Version: "1"}, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, nil)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "test-value" || r.URL.Path != "/test" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer host.Close()
	s := New(t.TempDir(), endpoint, gateway.NewAggregator(emptyRepo{}, gateway.AggregatorOptions{}))
	id, rid, _ := importForSettings(t, s, `{"docs":{"url":"https://example.org/mcp"}}`)
	in, err := s.ServerSettings(id, rid)
	check(t, err)
	in.Local = ServerOverride{Target: host.URL + "/test", Auth: "none", Entries: []SettingEntry{{Key: "X-API-Key", Value: "test-value"}}}
	in.ConfirmTarget = true
	result, err := s.TestSettings(t.Context(), id, rid, in)
	check(t, err)
	if !result.Success {
		t.Fatal(result)
	}
	st, err := s.load()
	check(t, err)
	if v := st.Data[rid]; v.Override != nil || v.Server.AuthType != m.AuthTypeAuto {
		t.Fatal("probe wrote draft")
	}
}

func TestSettingsStdioProcess(t *testing.T) {
	if len(os.Args) > 2 && os.Args[1] == "-test.run=^TestSettingsStdioProcess$" && os.Args[2] == "--" {
		if os.Getenv("PORTICO_SETTINGS_CHILD") != "yes" || !slices.Equal(os.Args[3:], []string{"--autoConnect", "--userDataDir=/tmp/with space"}) || os.Getenv("PORTICO_SETTINGS_REMOVE") != "" {
			os.Exit(2)
		}
		server := mcp.NewServer(&mcp.Implementation{Name: "stdio", Version: "1"}, nil)
		if server.Run(t.Context(), &mcp.StdioTransport{}) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	raw, err := json.Marshal(map[string]any{"browser": m.McpServer{Command: os.Args[0], Args: []string{"-test.run=^TestSettingsStdioProcess$", "--"}, Env: map[string]string{"PORTICO_SETTINGS_REMOVE": "yes"}}})
	check(t, err)
	s := New(t.TempDir(), endpoint, gateway.NewAggregator(emptyRepo{}, gateway.AggregatorOptions{}))
	id, rid, _ := importForSettings(t, s, string(raw))
	in, err := s.ServerSettings(id, rid)
	check(t, err)
	in.Local = ServerOverride{
		ArgsMode: "append", Args: []string{"--autoConnect", "--userDataDir=/tmp/with space"},
		Entries: []SettingEntry{{Key: "PORTICO_SETTINGS_CHILD", Value: "yes"}, {Key: "PORTICO_SETTINGS_REMOVE", Remove: true}},
	}
	_, err = s.SaveSettings(id, rid, in)
	check(t, err)
	servers, err := s.Servers()
	check(t, err)
	result, err := s.Probe(t.Context(), servers[0].ID)
	check(t, err)
	if !result.Success {
		t.Fatal(result)
	}
}

func TestOverrideUpdateReview(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	id, rid, file := importForSettings(t, s, `{"docs":{"url":"https://example.org/mcp","headers":{"Key":"old"}}}`)
	in, err := s.ServerSettings(id, rid)
	check(t, err)
	in.Local = ServerOverride{Entries: []SettingEntry{{Key: "KEY", Value: "local"}}}
	_, err = s.SaveSettings(id, rid, in)
	check(t, err)
	for _, tc := range []struct{ raw, change, notice string }{
		{`{"docs":{"url":"https://example.org/mcp","headers":{"key":"new"}}}`, "update", "overrideConflict"},
		{`{"docs":{"command":"other"}}`, "skip", "overrideBlocked"},
		{`{"alt":{"command":"other"}}`, "keep", "overrideRemoved"},
	} {
		put(t, file, tc.raw)
		v, err := s.Preview(t.Context(), Import{UpdateID: id})
		check(t, err)
		r := v.Plugin.item(rid)
		if r == nil || r.Change != tc.change || r.OverrideNotice != tc.notice {
			t.Fatal(r)
		}
		_, err = s.Apply(t.Context(), v.Token, "", nil)
		check(t, err)
		st, err := s.load()
		check(t, err)
		if st.Data[rid].effectiveServer().Headers["KEY"] != "local" {
			t.Fatal("override lost")
		}
	}
}
