package application

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"portico/internal/mcpgateway/domain"
)

// ErrAuthorizationRequired 让聚合器暂停重连，等待用户授权。
var ErrAuthorizationRequired = errors.New("需要完成 OAuth 授权")

const (
	// 授权流程从探测开始计时，包含浏览器登录和换取令牌。
	oauthFlowTimeout = 5 * time.Minute
	// 上游探测完成后，等待授权地址的时限。
	oauthPrepareTimeout = 45 * time.Second
	// 探测上游和访问授权服务时单次 HTTP 请求的时限。
	oauthHTTPTimeout = 30 * time.Second
	// 回调页等待换取令牌的时限，超时只确认收到回调。
	oauthCallbackWait = 20 * time.Second
	// 授权错误信息的显示长度上限。
	oauthMessageLimit = 200
	// 新令牌立即被拒时暂停刷新，避免反复消耗会轮换的刷新令牌。
	oauthFreshTokenWindow = time.Minute
)

type CredentialStore interface {
	// GetOAuthCredential 不存在时返回 (nil, nil)。
	GetOAuthCredential(ctx context.Context, serverID int64) (*domain.OAuthCredential, error)
	SaveOAuthCredential(ctx context.Context, cred domain.OAuthCredential) error
	DeleteOAuthCredential(ctx context.Context, serverID int64) error
}

type OAuthManagerOptions struct {
	// RedirectURL 注册给授权服务器的回调地址，须指向 CallbackHandler 的挂载点。
	RedirectURL string
	AppVersion  string
	// 探测、发现、注册与换取令牌共用的 HTTP 传输层。
	Transport http.RoundTripper
}

// OAuthManager 只在用户发起授权时注册客户端或等待浏览器回调。
// 后台连接可使用已有凭证或在自动模式下探测授权要求。
type OAuthManager struct {
	drafts        map[string]*draftGrant
	draftSequence int64
	store         CredentialStore
	redirectURL   string
	appVersion    string
	transport     http.RoundTripper
	httpClient    *http.Client

	mu      sync.Mutex
	sources map[int64]*storedTokenSource // 同一服务共享令牌源，避免并发使用轮换前的刷新令牌
	flows   map[string]*oauthFlow        // 按 state 匹配回调
	active  map[int64]*oauthFlow         // 按服务 ID 取消旧授权
	notify  func(serverID int64, err error)
}

func NewOAuthManager(store CredentialStore, opts OAuthManagerOptions) *OAuthManager {
	transport := opts.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	appVersion := opts.AppVersion
	if appVersion == "" {
		appVersion = "dev"
	}
	return &OAuthManager{
		drafts:      map[string]*draftGrant{},
		store:       store,
		redirectURL: opts.RedirectURL,
		appVersion:  appVersion,
		transport:   transport,
		httpClient:  &http.Client{Transport: transport, Timeout: oauthHTTPTimeout},
		sources:     make(map[int64]*storedTokenSource),
		flows:       make(map[string]*oauthFlow),
		active:      make(map[int64]*oauthFlow),
	}
}

// RedirectURL 注册给授权服务器的回调地址，供 UI 展示（预注册客户端需在第三方后台登记）。
func (m *OAuthManager) RedirectURL() string { return m.redirectURL }

func (m *OAuthManager) setNotifier(fn func(serverID int64, err error)) {
	m.mu.Lock()
	m.notify = fn
	m.mu.Unlock()
}

// 首次等待授权时没有失败原因，UI 无需显示错误。
func authorizationRequiredDetail(err error) string {
	msg := err.Error()
	idx := strings.Index(msg, ErrAuthorizationRequired.Error())
	if idx < 0 {
		return ""
	}
	detail := msg[idx+len(ErrAuthorizationRequired.Error()):]
	return strings.TrimLeft(detail, "：: ")
}

// Clear 删除某个服务的 OAuth 凭证并取消进行中的授权。
func (m *OAuthManager) Clear(ctx context.Context, serverID int64) error {
	m.Forget(serverID)
	return m.store.DeleteOAuthCredential(ctx, serverID)
}

// Forget 清除内存中的令牌源并取消授权，保留数据库中的凭证。
func (m *OAuthManager) Forget(serverID int64) {
	m.mu.Lock()
	delete(m.sources, serverID)
	flow := m.active[serverID]
	delete(m.active, serverID)
	m.mu.Unlock()
	if flow != nil {
		flow.cancel()
	}
}
