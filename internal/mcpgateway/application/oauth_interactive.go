package application

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"portico/internal/mcpgateway/domain"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// ---- 交互授权 ----

type callbackResult struct {
	code    string
	state   string
	iss     string
	errCode string
	errDesc string
}

type oauthFlow struct {
	serverID int64
	cancel   context.CancelFunc
	result   chan callbackResult // 容量 1：回调至多投递一次
	done     chan struct{}       // Authorize 返回后关闭
	err      error               // done 关闭后有效

	published bool // 授权 URL 已交给调用方（受 OAuthManager.mu 保护）
}

// Begin 为一个已落库的服务发起交互授权，返回需要在浏览器中打开的授权 URL。
// 之后的换令牌在后台完成，结果经 notifier 通知聚合器。
func (m *OAuthManager) Begin(ctx context.Context, cfg domain.McpServer) (string, error) {
	if cfg.ID == 0 {
		return "", errors.New("请先保存服务配置再授权")
	}
	if cfg.Type != domain.ServerTypeHTTP || (cfg.AuthType != domain.AuthTypeOAuth && cfg.AuthType != domain.AuthTypeAuto) {
		return "", errors.New("该服务未启用 OAuth 认证")
	}
	if m.redirectURL == "" {
		return "", errors.New("未配置 OAuth 回调地址")
	}

	flowCtx, cancel := context.WithTimeout(context.Background(), oauthFlowTimeout)
	flow := &oauthFlow{
		serverID: cfg.ID,
		cancel:   cancel,
		result:   make(chan callbackResult, 1),
		done:     make(chan struct{}),
	}
	m.mu.Lock()
	if prev := m.active[cfg.ID]; prev != nil {
		prev.cancel() // 同一服务只保留最新一次授权
	}
	m.active[cfg.ID] = flow
	m.mu.Unlock()

	req, resp, err := m.probe(ctx, cfg)
	if err != nil {
		m.finishFlow(flow, err)
		return "", err
	}

	urlCh := make(chan string, 1)
	handler, err := auth.NewAuthorizationCodeHandler(m.interactiveConfig(cfg, flow, urlCh))
	if err != nil {
		resp.Body.Close()
		m.finishFlow(flow, err)
		return "", fmt.Errorf("初始化 OAuth 流程失败: %w", err)
	}

	go func() {
		// Authorize 负责关闭 resp.Body。
		m.finishFlow(flow, handler.Authorize(flowCtx, req, resp))
	}()

	prepare := time.NewTimer(oauthPrepareTimeout)
	defer prepare.Stop()
	select {
	case authURL := <-urlCh:
		return authURL, nil
	case <-flow.done:
		return "", describeAuthorizeError(flow.err)
	case <-prepare.C:
		cancel()
		return "", errors.New("获取授权地址超时")
	case <-ctx.Done():
		cancel()
		return "", ctx.Err()
	}
}

// DetectOAuth 只探测用户选中的 MCP 端点，不发起发现、注册或浏览器登录。
func (m *OAuthManager) DetectOAuth(ctx context.Context, cfg domain.McpServer) bool {
	if cfg.Type != domain.ServerTypeHTTP || cfg.AuthType != domain.AuthTypeAuto || cfg.Validate() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, resp, err := m.probe(ctx, cfg)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// probe 发一次不带凭证的 initialize，取得上游的 401 质询（其中指向资源元数据）。
func (m *OAuthManager) probe(ctx context.Context, cfg domain.McpServer) (*http.Request, *http.Response, error) {
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"portico","version":%q}}}`, m.appVersion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, strings.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("构造探测请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	client := &http.Client{
		Transport: newStaticHeaderRoundTripper(m.transport, cfg.URL, cfg.Headers),
		Timeout:   oauthHTTPTimeout,
	}
	if cfg.AuthType == domain.AuthTypeAuto {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("连接上游失败: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized && (cfg.AuthType != domain.AuthTypeAuto || m.oauthChallenge(ctx, req, resp)):
		return req, resp, nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		resp.Body.Close()
		return nil, nil, errors.New("该服务未要求授权（不带凭证的请求已成功），请把认证方式改为“无”")
	default:
		resp.Body.Close()
		return nil, nil, fmt.Errorf("上游未返回授权质询（HTTP %d），无法发起 OAuth 授权", resp.StatusCode)
	}
}

func (m *OAuthManager) interactiveConfig(cfg domain.McpServer, flow *oauthFlow, urlCh chan<- string) *auth.AuthorizationCodeHandlerConfig {
	hc := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL:         m.redirectURL,
		RequestRefreshToken: true,
		// 回传的 iss 与预期一致即可接受，不要求授权服务器在元数据里声明支持。
		AcceptUnadvertisedIss: true,
		Client:                m.httpClient,
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			return m.awaitAuthorizationCode(ctx, flow, args.URL, urlCh)
		},
		NewTokenSource: func(_ context.Context, oc *oauth2.Config, tok *oauth2.Token) (oauth2.TokenSource, error) {
			return m.adoptToken(cfg.ID, oc, tok)
		},
	}
	if cfg.OAuthClientID != "" {
		creds := &oauthex.ClientCredentials{ClientID: cfg.OAuthClientID}
		if cfg.OAuthClientSecret != "" {
			creds.ClientSecretAuth = &oauthex.ClientSecretAuth{ClientSecret: cfg.OAuthClientSecret}
		}
		hc.PreregisteredClient = creds
		return hc
	}
	hc.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{
		Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName:              cfg.EffectiveOAuthClientName(),
			RedirectURIs:            []string{m.redirectURL},
			GrantTypes:              []string{"authorization_code", "refresh_token"},
			ResponseTypes:           []string{"code"},
			TokenEndpointAuthMethod: "none", // 本机应用保守不住密钥，按公共客户端注册
		},
	}
	return hc
}

// awaitAuthorizationCode 把授权 URL 交给调用方，然后等浏览器回调。
func (m *OAuthManager) awaitAuthorizationCode(ctx context.Context, flow *oauthFlow, authURL string, urlCh chan<- string) (*auth.AuthorizationResult, error) {
	parsed, err := url.Parse(authURL)
	if err != nil {
		return nil, fmt.Errorf("授权地址不合法: %w", err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		// 该 URL 会交给系统浏览器打开，不能是 file:、javascript: 之类的协议。
		return nil, fmt.Errorf("授权地址协议不受支持: %q", parsed.Scheme)
	}
	state := parsed.Query().Get("state")
	if state == "" {
		return nil, errors.New("授权地址缺少 state 参数")
	}

	m.mu.Lock()
	m.flows[state] = flow
	flow.published = true
	m.mu.Unlock()
	urlCh <- authURL

	select {
	case res := <-flow.result:
		if res.errCode != "" {
			return nil, fmt.Errorf("授权未通过：%s", truncateMessage(strings.TrimSpace(res.errCode+" "+res.errDesc)))
		}
		if res.code == "" {
			return nil, errors.New("回调缺少授权码")
		}
		return &auth.AuthorizationResult{Code: res.code, State: res.state, Iss: res.iss}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// adoptToken 授权码换到令牌后落库，并成为该服务唯一的 token source。
func (m *OAuthManager) adoptToken(serverID int64, oc *oauth2.Config, tok *oauth2.Token) (oauth2.TokenSource, error) {
	cred := domain.OAuthCredential{
		ServerID:     serverID,
		ClientID:     oc.ClientID,
		ClientSecret: oc.ClientSecret,
		AuthStyle:    int(oc.Endpoint.AuthStyle),
		AuthURL:      oc.Endpoint.AuthURL,
		TokenURL:     oc.Endpoint.TokenURL,
		RedirectURL:  oc.RedirectURL,
		Scopes:       oc.Scopes,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		Expiry:       tok.Expiry,
	}
	if serverID <= draftStart {
		if err := m.captureDraft(cred); err != nil {
			return nil, err
		}
		return oauth2.StaticTokenSource(tok), nil
	}
	if err := m.store.SaveOAuthCredential(context.Background(), cred); err != nil {
		return nil, fmt.Errorf("保存 OAuth 凭证失败: %w", err)
	}
	src := m.newStoredTokenSource(cred, time.Now())
	m.mu.Lock()
	m.sources[serverID] = src
	m.mu.Unlock()
	return src, nil
}

// finishFlow 收尾一次授权：注销 state、释放资源，并在用户已看到授权 URL 的
// 情况下把结果通知聚合器。
func (m *OAuthManager) finishFlow(flow *oauthFlow, err error) {
	m.mu.Lock()
	for state, f := range m.flows {
		if f == flow {
			delete(m.flows, state)
		}
	}
	superseded := m.active[flow.serverID] != flow
	if !superseded {
		delete(m.active, flow.serverID)
	}
	published := flow.published
	if flow.serverID <= draftStart {
		published = false
		if err != nil {
			for ref, g := range m.drafts {
				if g.cfg.ID == flow.serverID {
					delete(m.drafts, ref)
				}
			}
		}
	}
	notify := m.notify
	m.mu.Unlock()

	flow.err = err
	close(flow.done)
	flow.cancel()

	if notify == nil || !published {
		return // URL 尚未交出时，错误已由 Begin 直接返回给调用方
	}
	if err != nil && superseded {
		return // 被新的授权或清除操作取代，不是用户需要关心的失败
	}
	notify(flow.serverID, describeAuthorizeError(err))
}

// describeAuthorizeError 把 SDK 的英文错误补上用户能据此行动的说明。
func describeAuthorizeError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("授权超时，请重新发起")
	case errors.Is(err, context.Canceled):
		return errors.New("授权已取消")
	case strings.Contains(msg, "failed to register client"):
		return fmt.Errorf("授权服务器拒绝了客户端注册：该服务可能只允许白名单内的客户端，或需要在高级选项里填写预注册的 Client ID（%s）", truncateMessage(msg))
	case strings.Contains(msg, "no configured client registration methods"):
		return errors.New("授权服务器不支持动态客户端注册，请在高级选项里填写预注册的 Client ID")
	}
	return fmt.Errorf("OAuth 授权失败: %s", truncateMessage(msg))
}

func truncateMessage(msg string) string {
	runes := []rune(msg)
	if len(runes) <= oauthMessageLimit {
		return msg
	}
	return string(runes[:oauthMessageLimit]) + "…"
}
