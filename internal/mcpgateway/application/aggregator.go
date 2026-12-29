// Package application MCP 聚合网关的应用层：上游连接池、工具注册表与转发。
package application

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"sync"
	"time"

	"portico/internal/mcpgateway/domain"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Repository 消费端定义的存储接口，infrastructure.SQLiteStore 结构性满足。
type Repository interface {
	List(ctx context.Context) ([]domain.McpServer, error)
	Create(ctx context.Context, server *domain.McpServer) error
	Update(ctx context.Context, server domain.McpServer) error
	Delete(ctx context.Context, id int64) error
	SetEnabled(ctx context.Context, id int64, enabled bool) error
}

// UpstreamSession 窄化 *mcp.ClientSession 便于测试注入假上游。
type UpstreamSession interface {
	ListTools(ctx context.Context, params *mcp.ListToolsParams) (*mcp.ListToolsResult, error)
	// Tools 自动翻页遍历全部工具。
	Tools(ctx context.Context, params *mcp.ListToolsParams) iter.Seq2[*mcp.Tool, error]
	CallTool(ctx context.Context, params *mcp.CallToolParams) (*mcp.CallToolResult, error)
	Close() error
}

// Connector 建立到上游的会话；测试可注入假实现。
type Connector func(ctx context.Context, cfg domain.McpServer) (UpstreamSession, error)

// 上游连接状态机。
const (
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateFailed     = "failed"
	StateDisabled   = "disabled"
	// StateNeedsAuth 上游要求 OAuth 授权：等用户在 UI 里发起授权，不做退避重连。
	StateNeedsAuth = "needs_auth"
)

const (
	connectTimeout = 10 * time.Second
	// sessionTimeout 与 Codex 从不 DELETE 会话（实测 1.8% 关闭率）的行为互补，
	// 同时缓解 go-sdk #499 的 abandoned session goroutine 泄漏。
	sessionTimeout = 30 * time.Minute
	// 只有同步失败或存在失败上游时才需要定时唤醒；正常空闲不读数据库。
	reconcileErrorInitialDelay = time.Second
	reconcileErrorMaxDelay     = 30 * time.Second
	maxCallToolTools           = 2048 // Codex MAX_MCP_CATALOG_ITEMS，超过则该端点 tools/list 整体失败
)

// 重连退避：2s→5s→15s→30s 封顶，持续重试（上游可能只是慢启动）。
var backoffSteps = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}

// 收窄协议版本：2026-07-28 仅接受 stateless 传输，而 stateful 是
// tools/list_changed 推送的前提；收窄后协商落在 2025-11-25，客户端无感。
var supportedProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type upstream struct {
	cfg                 domain.McpServer
	fingerprint         string
	session             UpstreamSession
	state               string
	err                 string
	toolNames           []string
	toolDetails         []ToolInfo // 与 toolNames 同生共灭：注册时填充、摘除时清空
	backoffIdx          int
	nextRetry           time.Time
	discovered, invoked map[string]bool
	generation          int64 // 全局代际号，防止迟到的连接结果落在已变更的记录上
}

// Aggregator MCP 聚合器：单例 mcp.Server + 上游连接池 + 工具注册表。
type Aggregator struct {
	repo      Repository
	connect   Connector
	mcpServer *mcp.Server
	handler   http.Handler
	shared    map[int64]domain.McpServer
	bound     map[int64]*boundServer
	bindings  map[string]int64
	called    map[string]bool
	seen      map[string]bool

	mu              sync.Mutex
	ups             map[int64]*upstream
	tools           map[string]toolRef
	genSeq          int64
	configRevision  uint64 // 丢弃配置撤销前已在读取的 SQLite 快照
	catalogRevision uint64
	catalog         []ToolInfo
	catalogDirty    bool          // 有工具被摘除、目录尚未重建，见 flushCatalogLocked
	closed          bool          // Close 后置位，阻止一切新连接/注册
	syncCh          chan struct{} // cap 1，合并连续变更
	stopCh          chan struct{}
	wg              sync.WaitGroup

	now func() time.Time // 测试钩子
}

type toolRef struct {
	serverID     int64
	upstreamName string
	published    *mcp.Tool // 每次注册独有，区分同名工具被撤销后重新发布
}

// AggregatorOptions 聚合器选项。
type AggregatorOptions struct {
	AppVersion string
	Connector  Connector // nil → 默认 stdio/http connector
	// OAuth 代持上游 OAuth 凭证；nil 时 authType=oauth 的上游无法连接。
	OAuth *OAuthManager
}

// NewAggregator 创建聚合器；opts 零值可用（默认 connector、无版本号）。
func NewAggregator(repo Repository, opts AggregatorOptions) *Aggregator {
	a := &Aggregator{
		called: map[string]bool{}, seen: map[string]bool{}, catalogRevision: 1, // 版本 0 留给“尚无快照”的调用方，保证首次轮询必定拿到目录
		repo:   repo,
		ups:    make(map[int64]*upstream),
		tools:  make(map[string]toolRef),
		syncCh: make(chan struct{}, 1),
		stopCh: make(chan struct{}),
		now:    time.Now,
	}
	connect := opts.Connector
	if connect == nil {
		connect = defaultConnector(opts.AppVersion, a.onUpstreamToolsChanged, opts.OAuth)
	}
	a.connect = connect
	if opts.OAuth != nil {
		opts.OAuth.setNotifier(a.onOAuthResult)
	}
	a.mcpServer = mcp.NewServer(
		&mcp.Implementation{Name: "portico", Version: opts.AppVersion},
		&mcp.ServerOptions{
			HasTools:                  true, // 工具在客户端 Connect 之后动态注册，capability 不能靠推断
			SupportedProtocolVersions: supportedProtocolVersions,
		})
	a.mcpServer.AddReceivingMiddleware(a.observeDiscovery)
	a.handler = mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return a.mcpServer },
		&mcp.StreamableHTTPOptions{SessionTimeout: sessionTimeout})
	return a
}

// Handler 返回挂在 relay 上的 streamable HTTP 入口。
func (a *Aggregator) Handler() http.Handler { return http.HandlerFunc(a.serveBound) }

// TestConnection 用独立临时连接探测配置可达性，不进连接池。
func (a *Aggregator) TestConnection(ctx context.Context, cfg domain.McpServer) (domain.TestResult, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	session, err := a.connect(ctx, cfg)
	if err != nil {
		return domain.TestResult{
			Success:    false,
			Error:      err.Error(),
			NeedsAuth:  errors.Is(err, ErrAuthorizationRequired),
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}
	defer func() { _ = session.Close() }()
	count := 0
	for _, err := range session.Tools(ctx, nil) {
		if err != nil {
			// 初始化成功但 tools/list 失败：如实上报失败，不能计成工具数
			return domain.TestResult{Success: false, Error: err.Error(), DurationMs: time.Since(start).Milliseconds()}, nil
		}
		count++
	}
	return domain.TestResult{Success: true, ToolCount: count, DurationMs: time.Since(start).Milliseconds()}, nil
}

// Close 停止 reconciler 并关闭全部上游会话（含 stdio 子进程）。
// closed 置位先于拆除：此后 syncOnce 不再产生新连接、finishConnect 丢弃
// 迟到的结果并立即关会话，wg.Add 全部收敛在持锁区段内，因此 wg.Wait
// 返回时不存在漏关的会话。
func (a *Aggregator) Close(ctx context.Context) error {
	select {
	case <-a.stopCh:
	default:
		close(a.stopCh)
	}
	a.mu.Lock()
	a.closed = true
	for id := range a.ups {
		a.teardownLocked(id)
	}
	a.flushCatalogLocked()
	a.mu.Unlock()

	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
