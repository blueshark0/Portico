package plugins

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	gateway "portico/internal/mcpgateway/application"
	d "portico/internal/skills/domain"
)

// 只记录请求阶段和状态，避免输出 OAuth state、授权链接及注册凭据。
type liveOAuthTransport struct {
	t         *testing.T
	challenge bool
}

func (tr *liveOAuthTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		tr.t.Logf("%s %s%s: %v", r.Method, r.URL.Host, r.URL.Path, err)
		return nil, err
	}
	tr.t.Logf("%s %s%s HTTP %d", r.Method, r.URL.Host, r.URL.Path, resp.StatusCode)
	if r.URL.Path == "/mcp" && resp.StatusCode == http.StatusUnauthorized {
		tr.challenge = true
		tr.t.Logf("WWW-Authenticate present=%v", resp.Header.Get("WWW-Authenticate") != "")
	}
	return resp, nil
}

// 显式运行才会在真实授权服务器动态注册客户端。仅访问授权入口，不登录、不换令牌。
// PORTICO_LIVE_OAUTH=1 go test -count=1 -v ./internal/plugins -run '^TestLivePluginOAuth$/^figma$'
// 服务 URL 和 Figma 请求头取自 docs/plugin-management/README.md 的固定版本清单。
func TestLivePluginOAuth(t *testing.T) {
	if os.Getenv("PORTICO_LIVE_OAUTH") != "1" {
		t.Skip("set PORTICO_LIVE_OAUTH=1 for live OAuth registration")
	}
	for _, tc := range []struct{ name, config string }{
		{"figma", `{"mcpServers":{"figma":{"type":"http","url":"https://mcp.figma.com/mcp","headers":{"X-Figma-Plugin-Bundle":"figma_prod@2_2_211"}}}}`},
		{"notion", `{"mcpServers":{"notion":{"type":"http","url":"https://mcp.notion.com/mcp"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
			defer cancel()
			s := New(t.TempDir(), endpoint, nil)
			tr := &liveOAuthTransport{t: t}
			s.OAuth = gateway.NewOAuthManager(nil, gateway.OAuthManagerOptions{RedirectURL: endpoint + "/oauth/callback", Transport: tr})
			v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "config"}, Config: tc.config})
			check(t, err)
			r := v.Plugin.Resources[0]
			if r.OAuthState != "auto" {
				t.Fatal("expected automatic authentication detection")
			}
			required, err := s.DetectPreviewOAuth(ctx, v.Token, r.ID)
			check(t, err)
			if !tr.challenge || !required {
				t.Fatalf("401 observed=%v, detected OAuth=%v", tr.challenge, required)
			}
			t.Log("401 detected as OAuth")
			auth, err := s.AuthorizePreview(ctx, v.Token, r.ID)
			check(t, err)
			defer s.CancelAuthorization(auth.Ref)
			u, err := url.Parse(auth.URL)
			if err != nil || u.Scheme != "https" || u.User != nil ||
				!(u.Hostname() == tc.name+".com" || strings.HasSuffix(u.Hostname(), "."+tc.name+".com")) {
				t.Fatal("unexpected authorization origin")
			}
			q := u.Query()
			if q.Get("response_type") != "code" || q.Get("redirect_uri") != s.OAuth.RedirectURL() ||
				q.Get("client_id") == "" || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" ||
				q.Get("code_challenge") == "" || s.OAuth.DraftState(auth.Ref) != "pending" {
				t.Fatal("invalid authorization parameters or draft state")
			}
			t.Logf("OAuth ready at %s%s, state, localhost callback and S256 verified", u.Host, u.Path)
			client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, auth.URL, nil)
			if err != nil {
				t.Fatal("invalid authorization URL")
			}
			resp, err := client.Do(req)
			if err != nil {
				var ue *url.Error
				if errors.As(err, &ue) {
					t.Fatalf("authorization request failed: %v", ue.Err)
				}
				t.Fatal("authorization request failed")
			}
			defer resp.Body.Close()
			t.Logf("authorization entry HTTP %d", resp.StatusCode)
			if location, err := resp.Location(); err == nil {
				t.Logf("redirect to %s%s", location.Host, location.Path)
				if location.Query().Has("error") {
					t.Fatal("OAuth error redirect")
				}
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 400 {
				t.Fatal("authorization entry rejected request")
			}
		})
	}
}
