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
	result   chan callbackResult // 每次授权至多收到一次回调
	done     chan struct{}       // 流程结束时关闭，包括准备阶段失败
	err      error               // done 关闭后有效

	published bool // 授权地址已可发送，受 OAuthManager.mu 保护
	setupHTTP int
}

// Begin 为已保存的服务或临时草稿生成浏览器授权地址，随后在后台等候回调并换取令牌。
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
		return "", setupFailure(flow.err, flow.setupHTTP)
	case <-prepare.C:
		cancel()
		return "", setupFailure(context.DeadlineExceeded, 0)
	case <-ctx.Done():
		cancel()
		return "", ctx.Err()
	}
}

// DetectOAuth 检查上游质询，必要时查询同源资源元数据，不注册客户端或启动登录。
func (m *OAuthManager) DetectOAuth(ctx context.Context, cfg domain.McpServer) (bool, error) {
	if cfg.Type != domain.ServerTypeHTTP || cfg.AuthType != domain.AuthTypeAuto || cfg.Validate() != nil {
		return false, errors.New("invalid_server")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, resp, err := m.probe(ctx, cfg)
	if errors.Is(err, errNoChallenge) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	return true, nil
}

var errNoChallenge = errors.New("该服务未要求授权（不带凭证的请求已成功），请把认证方式改为“无”")

// 探测请求携带配置的静态头，不额外附加 OAuth 令牌。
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
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, setupFailure(err, 0)
		}
		return nil, nil, &setupError{"oauthNetwork", 0, "无法连接 OAuth 上游"}
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized && (cfg.AuthType != domain.AuthTypeAuto || m.oauthChallenge(ctx, req, resp)):
		return req, resp, nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		resp.Body.Close()
		return nil, nil, errNoChallenge
	default:
		resp.Body.Close()
		return nil, nil, &setupError{"oauthChallenge", resp.StatusCode, "上游未返回可识别的 OAuth 授权质询"}
	}
}

func (m *OAuthManager) interactiveConfig(cfg domain.McpServer, flow *oauthFlow, urlCh chan<- string) *auth.AuthorizationCodeHandlerConfig {
	client := *m.httpClient
	client.Transport = setupTransport{base: m.transport, flow: flow}
	hc := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL:         m.redirectURL,
		RequestRefreshToken: true,
		// 回传的 iss 与预期一致即可接受，不要求授权服务器在元数据里声明支持。
		AcceptUnadvertisedIss: true,
		Client:                &client,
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
			TokenEndpointAuthMethod: "none", // 桌面应用无法保管共享密钥，按公共客户端注册
		},
	}
	return hc
}

func (m *OAuthManager) awaitAuthorizationCode(ctx context.Context, flow *oauthFlow, authURL string, urlCh chan<- string) (*auth.AuthorizationResult, error) {
	parsed, err := url.Parse(authURL)
	if err != nil {
		return nil, fmt.Errorf("授权地址不合法: %w", err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		// 系统浏览器会打开该地址，须排除脚本和本地文件协议。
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

// 草稿凭证暂存内存，保存服务时再提交。已保存服务的凭证直接落库并更新令牌源。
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

// 聚合器只接收已发布授权地址的非草稿流程的结果。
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
		return // 准备阶段的错误由 Begin 返回，草稿结果由调用方查询
	}
	if err != nil && superseded {
		return // 被新授权或清除操作取代后忽略旧流程的错误
	}
	notify(flow.serverID, describeAuthorizeError(err))
}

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
