// Package application 管理 MCP 上游会话、工具注册和调用转发。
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

type Connector func(ctx context.Context, cfg domain.McpServer) (UpstreamSession, error)

const (
	StateConnecting = "connecting"
	StateConnected  = "connected"
	StateFailed     = "failed"
	StateDisabled   = "disabled"
	// StateNeedsAuth 等待用户授权，暂停退避重连。
	StateNeedsAuth = "needs_auth"
)

const (
	connectTimeout = 10 * time.Second
	// 部分客户端未主动删除会话，超时回收可避免空闲会话长期占用 goroutine。
	sessionTimeout = 30 * time.Minute
	// 只有同步失败或存在失败上游时才需要定时唤醒；正常空闲不读数据库。
	reconcileErrorInitialDelay = time.Second
	reconcileErrorMaxDelay     = 30 * time.Second
	maxCallToolTools           = 2048 // Codex MAX_MCP_CATALOG_ITEMS，超过则该端点 tools/list 整体失败
)

// 上游可能启动较慢，退避到上限后仍定期重试。
var backoffSteps = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}

// 工具变更推送依赖有状态会话。SDK 对 2026-07-28 起的 HTTP 协议只支持无状态传输。
var supportedProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

type upstream struct {
	cfg                 domain.McpServer
	fingerprint         string
	session             UpstreamSession
	state               string
	err                 string
	toolNames           []string
	toolDetails         []ToolInfo // 与工具名同步注册和清空
	backoffIdx          int
	nextRetry           time.Time
	discovered, invoked map[string]bool
	generation          int64 // 全局代际号，防止迟到的连接结果落在已变更的记录上
}

// Aggregator 管理共享网关和待确认绑定的独立工具目录。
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
	catalogDirty    bool          // 批量摘除工具后统一重建目录
	closed          bool          // 拆除会话前置位，防止再安排连接任务
	syncCh          chan struct{} // 合并连续的配置变更
	stopCh          chan struct{}
	wg              sync.WaitGroup

	now func() time.Time // 测试钩子
}

type toolRef struct {
	serverID     int64
	upstreamName string
	published    *mcp.Tool // 每次注册独有，区分同名工具被撤销后重新发布
}

type AggregatorOptions struct {
	AppVersion string
	Connector  Connector // 默认按配置选择 stdio 或 HTTP
	// 默认连接器访问 OAuth 服务时需要凭证管理器。
	OAuth *OAuthManager
}

// NewAggregator 使用零值选项时启用默认连接器，不配置 OAuth 管理器。
func NewAggregator(repo Repository, opts AggregatorOptions) *Aggregator {
	a := &Aggregator{
		called: map[string]bool{}, seen: map[string]bool{}, catalogRevision: 1, // 预留零版本，首次轮询总能拿到目录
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
			return domain.TestResult{Success: false, Error: err.Error(), DurationMs: time.Since(start).Milliseconds()}, nil
		}
		count++
	}
	return domain.TestResult{Success: true, ToolCount: count, DurationMs: time.Since(start).Milliseconds()}, nil
}

// Close 等待上游会话关闭，包括正在建立的连接。
// 等待超时时返回上下文错误，剩余清理仍在后台进行。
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
