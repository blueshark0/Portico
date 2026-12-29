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

// ErrAuthorizationRequired 上游要求 OAuth 授权而网关手里没有可用令牌。
// 聚合器据此把上游置为 needs_auth：等用户授权，而不是按故障退避重连。
var ErrAuthorizationRequired = errors.New("需要完成 OAuth 授权")

const (
	// oauthFlowTimeout 用户在浏览器里完成登录的最长等待时间。
	oauthFlowTimeout = 5 * time.Minute
	// oauthPrepareTimeout 拿到授权 URL 之前（探测、发现、注册）的总时限。
	oauthPrepareTimeout = 45 * time.Second
	// oauthHTTPTimeout 单次发现/注册/换令牌请求的时限。
	oauthHTTPTimeout = 30 * time.Second
	// oauthCallbackWait 回调页等待换令牌结果的时限，超时则只告知“已收到”。
	oauthCallbackWait = 20 * time.Second
	// oauthMessageLimit 展示授权服务器回传的错误文本时的截断长度。
	oauthMessageLimit = 200
	// oauthFreshTokenWindow 刚签发的访问令牌在这段时间内仍被上游拒绝，说明问题
	// 不在令牌过期，再刷新也无济于事（还会白白消耗轮换的刷新令牌）。
	oauthFreshTokenWindow = time.Minute
)

// CredentialStore OAuth 凭证的存储接口，infrastructure.SQLiteStore 结构性满足。
type CredentialStore interface {
	// GetOAuthCredential 不存在时返回 (nil, nil)。
	GetOAuthCredential(ctx context.Context, serverID int64) (*domain.OAuthCredential, error)
	SaveOAuthCredential(ctx context.Context, cred domain.OAuthCredential) error
	DeleteOAuthCredential(ctx context.Context, serverID int64) error
}

// OAuthManagerOptions OAuth 管理器选项。
type OAuthManagerOptions struct {
	// RedirectURL 注册给授权服务器的回调地址，须指向 CallbackHandler 的挂载点。
	RedirectURL string
	AppVersion  string
	// Transport 发现、注册、换令牌及探测请求使用的底层传输；nil → http.DefaultTransport。
	Transport http.RoundTripper
}

// OAuthManager 代持上游 MCP 服务的 OAuth 凭证，并驱动交互式授权。
//
// 两条路径严格分开：后台连接（reconciler）只使用已保存的令牌，绝不发起注册
// 或等待用户；只有用户显式触发的 Begin 才走完整的授权码流程。
type OAuthManager struct {
	drafts        map[string]*draftGrant
	draftSequence int64
	store         CredentialStore
	redirectURL   string
	appVersion    string
	transport     http.RoundTripper
	httpClient    *http.Client

	mu      sync.Mutex
	sources map[int64]*storedTokenSource // 每个服务唯一：刷新令牌会轮换，不能各持一份
	flows   map[string]*oauthFlow        // state → 进行中的授权
	active  map[int64]*oauthFlow         // serverID → 进行中的授权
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

// setNotifier 注册授权结果回调（由聚合器在构造时设置）。err 为 nil 表示授权成功。
func (m *OAuthManager) setNotifier(fn func(serverID int64, err error)) {
	m.mu.Lock()
	m.notify = fn
	m.mu.Unlock()
}

// authorizationRequiredDetail 取出 ErrAuthorizationRequired 之后附带的原因；
// 单纯“还没授权过”时返回空串，UI 不需要为此展示一条错误。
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

// Forget 丢弃某个服务的内存态（缓存的 token source、进行中的授权），不动数据库。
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
