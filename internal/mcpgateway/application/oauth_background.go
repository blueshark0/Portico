package application

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"portico/internal/mcpgateway/domain"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// ---- 后台连接：只用已保存的令牌 ----

// 显式 OAuth 连接没有令牌时直接等待授权，自动模式则先匿名连接。
func (m *OAuthManager) handlerFor(ctx context.Context, cfg domain.McpServer) (auth.OAuthHandler, error) {
	src, err := m.tokenSource(ctx, cfg.ID)
	if err != nil {
		return nil, err
	}
	if src == nil {
		if cfg.AuthType == domain.AuthTypeAuto {
			return challengeHandler{m}, nil
		}
		return nil, ErrAuthorizationRequired
	}
	return backgroundOAuthHandler{src: src}, nil
}

func (m *OAuthManager) tokenSource(ctx context.Context, serverID int64) (*storedTokenSource, error) {
	if serverID == 0 {
		return nil, nil // 尚未落库的配置不可能有凭证
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if src, ok := m.sources[serverID]; ok {
		return src, nil
	}
	cred, err := m.store.GetOAuthCredential(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("读取 OAuth 凭证失败: %w", err)
	}
	if cred == nil {
		return nil, nil
	}
	src := m.newStoredTokenSource(*cred, time.Time{})
	m.sources[serverID] = src
	return src, nil
}

// issuedAt 为该令牌的签发时刻；从数据库加载的旧令牌传零值。
func (m *OAuthManager) newStoredTokenSource(cred domain.OAuthCredential, issuedAt time.Time) *storedTokenSource {
	return &storedTokenSource{
		cred:     cred,
		store:    m.store,
		issuedAt: issuedAt,
		// 刷新发生在连接的整个生命周期里，不能绑定某次请求的 ctx。
		refreshCtx: context.WithValue(context.Background(), oauth2.HTTPClient, m.httpClient),
	}
}

// storedTokenSource 以数据库中的凭证为准的 token source：过期时刷新，
// 刷新结果（含轮换后的刷新令牌）立即落库。
type storedTokenSource struct {
	store      CredentialStore
	refreshCtx context.Context

	mu       sync.Mutex
	cred     domain.OAuthCredential
	issuedAt time.Time // 当前访问令牌由本进程换得/刷新的时刻；零值表示来自数据库
}

func (s *storedTokenSource) Token() (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tok := s.tokenLocked(); tok.Valid() {
		return tok, nil
	}
	return s.refreshLocked()
}

func (s *storedTokenSource) tokenLocked() *oauth2.Token {
	return &oauth2.Token{
		AccessToken:  s.cred.AccessToken,
		RefreshToken: s.cred.RefreshToken,
		TokenType:    s.cred.TokenType,
		Expiry:       s.cred.Expiry,
	}
}

// refreshAfterRejection 上游以 401 拒绝了 rejected 这枚访问令牌时强制刷新一次
// （令牌可能被吊销，或授权服务器没给有效期）。别的请求已经换过令牌时直接复用。
func (s *storedTokenSource) refreshAfterRejection(rejected string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rejected != "" && rejected != s.cred.AccessToken {
		return nil
	}
	if !s.issuedAt.IsZero() && time.Since(s.issuedAt) < oauthFreshTokenWindow {
		return fmt.Errorf("%w：刚签发的访问令牌仍被上游拒绝", ErrAuthorizationRequired)
	}
	_, err := s.refreshLocked()
	return err
}

func (s *storedTokenSource) refreshLocked() (*oauth2.Token, error) {
	if s.cred.RefreshToken == "" {
		return nil, fmt.Errorf("%w：访问令牌已失效且没有刷新令牌", ErrAuthorizationRequired)
	}
	cfg := &oauth2.Config{
		ClientID:     s.cred.ClientID,
		ClientSecret: s.cred.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL:   s.cred.AuthURL,
			TokenURL:  s.cred.TokenURL,
			AuthStyle: oauth2.AuthStyle(s.cred.AuthStyle),
		},
		RedirectURL: s.cred.RedirectURL,
		Scopes:      s.cred.Scopes,
	}
	// 只带刷新令牌，迫使 oauth2 走刷新而不是复用旧的访问令牌。
	tok, err := cfg.TokenSource(s.refreshCtx, &oauth2.Token{RefreshToken: s.cred.RefreshToken}).Token()
	if err != nil {
		var retrieveErr *oauth2.RetrieveError
		if errors.As(err, &retrieveErr) && isAuthorizationRejected(retrieveErr) {
			// 刷新令牌或客户端注册已失效，只能重新授权。
			return nil, fmt.Errorf("%w：刷新令牌被拒绝（%s）", ErrAuthorizationRequired, retrieveErrorSummary(retrieveErr))
		}
		return nil, fmt.Errorf("刷新 OAuth 令牌失败: %w", err)
	}
	s.issuedAt = time.Now()
	s.cred.AccessToken = tok.AccessToken
	s.cred.TokenType = tok.TokenType
	s.cred.Expiry = tok.Expiry
	if tok.RefreshToken != "" {
		s.cred.RefreshToken = tok.RefreshToken
	}
	if err := s.store.SaveOAuthCredential(context.Background(), s.cred); err != nil {
		// 内存里的令牌仍可用；但若刷新令牌已轮换，重启后需要重新授权。
		log.Printf("mcpgateway: 保存上游 #%d 刷新后的 OAuth 令牌失败: %v", s.cred.ServerID, err)
	}
	return s.tokenLocked(), nil
}

func isAuthorizationRejected(err *oauth2.RetrieveError) bool {
	switch err.ErrorCode {
	case "invalid_grant", "invalid_client", "unauthorized_client":
		return true
	}
	return err.Response != nil &&
		(err.Response.StatusCode == http.StatusBadRequest || err.Response.StatusCode == http.StatusUnauthorized)
}

func retrieveErrorSummary(err *oauth2.RetrieveError) string {
	if err.ErrorCode != "" {
		return err.ErrorCode
	}
	if err.Response != nil {
		return err.Response.Status
	}
	return "unknown"
}

// 自动模式在实际 MCP 请求上观察质询。后台不注册客户端、不访问授权服务器。
type challengeHandler struct{ manager *OAuthManager }

func (challengeHandler) TokenSource(context.Context) (oauth2.TokenSource, error) {
	return nil, nil
}

func (h challengeHandler) Authorize(ctx context.Context, req *http.Request, resp *http.Response) error {
	resp.Body.Close()
	if h.manager.oauthChallenge(ctx, req, resp) {
		return ErrAuthorizationRequired
	}
	return fmt.Errorf("上游拒绝请求（HTTP %d）", resp.StatusCode)
}

func (m *OAuthManager) oauthChallenge(ctx context.Context, req *http.Request, resp *http.Response) bool {
	if resp.StatusCode != http.StatusUnauthorized {
		return false
	}
	// 重定向目标的登录要求不能用于判定原服务。
	if resp.Request != nil && resp.Request.URL.String() != req.URL.String() {
		return false
	}
	headers := resp.Header.Values("WWW-Authenticate")
	if len(headers) == 0 {
		return m.hasResourceMetadata(ctx, req)
	}
	challenges, err := oauthex.ParseWWWAuthenticate(headers)
	if err != nil {
		return false
	}
	for _, c := range challenges {
		if c.Scheme == "bearer" {
			return true
		}
	}
	return false
}

// 对没有质询头的 401 按 MCP 规范检查路径和根目录的受保护资源元数据。
// 只访问同源地址，不带配置请求头、查询参数或重定向，也不联系授权服务器。
func (m *OAuthManager) hasResourceMetadata(ctx context.Context, req *http.Request) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client := &http.Client{Transport: m.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	origin := req.URL.Scheme + "://" + req.URL.Host
	base := origin + "/.well-known/oauth-protected-resource"
	path := req.URL.EscapedPath()
	for _, suffix := range []string{path, ""} {
		meta, err := oauthex.GetProtectedResourceMetadata(ctx, base+suffix, origin+suffix, client)
		if err == nil && meta != nil {
			return len(meta.AuthorizationServers) > 0
		}
		if path == "" || ctx.Err() != nil {
			break
		}
	}
	return false
}

// backgroundOAuthHandler 后台连接使用的 auth.OAuthHandler：从不弹浏览器。
type backgroundOAuthHandler struct {
	src *storedTokenSource
}

func (h backgroundOAuthHandler) TokenSource(context.Context) (oauth2.TokenSource, error) {
	return h.src, nil
}

// Authorize 在上游返回 401/403 时被传输层调用；返回 nil 表示可以重试原请求。
func (h backgroundOAuthHandler) Authorize(_ context.Context, req *http.Request, resp *http.Response) error {
	defer resp.Body.Close()
	defer io.Copy(io.Discard, resp.Body)

	if resp.StatusCode == http.StatusForbidden {
		challenges, _ := oauthex.ParseWWWAuthenticate(resp.Header[http.CanonicalHeaderKey("WWW-Authenticate")])
		if !hasInsufficientScope(challenges) {
			// 与令牌无关的 403：交回传输层按普通响应处理。
			return nil
		}
		return fmt.Errorf("%w：已授权的权限范围不足", ErrAuthorizationRequired)
	}
	rejected := strings.TrimSpace(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
	return h.src.refreshAfterRejection(rejected)
}

func hasInsufficientScope(challenges []oauthex.Challenge) bool {
	for _, c := range challenges {
		if c.Scheme == "bearer" && c.Params["error"] == "insufficient_scope" {
			return true
		}
	}
	return false
}
