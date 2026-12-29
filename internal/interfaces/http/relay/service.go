package relay

import (
	"context"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	observabilitydomain "portico/internal/observability/domain"
	routingapp "portico/internal/routing/application"
	sessionapp "portico/internal/sessions/application"
	"portico/internal/shared/kernel"
	"portico/internal/shared/worker"
)

const (
	requestLogBufferSize      = 4096
	requestLogBatchSize       = 100
	requestLogFlushInterval   = 15 * time.Second
	requestLogCleanupInterval = 6 * time.Hour

	sessionUpdateBufferSize    = 512
	sessionUpdateBatchSize     = 50
	sessionUpdateFlushInterval = 500 * time.Millisecond
)

type sessionUpdateRequest struct {
	platform   string
	sessionID  string
	generation uint64
}

// SessionBinder 通过会话代次防止在途请求恢复已解除的绑定。
type SessionBinder interface {
	GetSessionProviderSnapshot(platform, sessionID string) (kernel.ProviderID, uint64, error)
	SessionGeneration(platform, sessionID string) uint64
	InvalidateSession(platform, sessionID string)
	BindSessionToProviderGeneration(platform, sessionID string, providerID kernel.ProviderID, generation uint64) error
	RecordSessionSuccessGeneration(platform, sessionID string, providerID kernel.ProviderID, generation uint64) (current, persist bool)
	UpdateSessionSuccessGeneration(platform, sessionID string, generation uint64) error
	ClearPendingSessionSuccess(platform, sessionID string)
	// RecordSessionBackground 记录 Codex 会话可见性，已知不变时跳过写库。
	RecordSessionBackground(platform, sessionID string, background bool, generation uint64) error
}

type TokenUsageParser interface {
	Parse(data string, usage *observabilitydomain.RequestLog)
}

type MCPGateway interface {
	Handler() http.Handler
	Close(ctx context.Context) error
}

// Options 中的依赖均可省略，未提供的功能单独停用。
type Options struct {
	// SessionCache 为空时跳过会话绑定。
	SessionCache SessionBinder
	// RequestLogSink 为空时不写请求日志。
	RequestLogSink worker.BatchProcessor[*observabilitydomain.RequestLog]
	// TokenParserFor 为空时不解析用量。
	TokenParserFor func(platform kernel.Platform) TokenUsageParser
	// RetentionCleanup 为空时不启动定时清理。
	RetentionCleanup func() error
	// MCPGateway 为空时不挂载网关路由。
	MCPGateway MCPGateway
	// MCPOAuthCallback 为空时不注册浏览器回调路由。
	MCPOAuthCallback http.Handler
}

type Server struct {
	routingService      *routingapp.Service
	sessionService      *sessionapp.Service
	sessionCache        SessionBinder
	tokenParserFor      func(platform kernel.Platform) TokenUsageParser
	retentionCleanup    func() error
	requestLogSink      worker.BatchProcessor[*observabilitydomain.RequestLog]
	listener            net.Listener
	server              *http.Server
	addr                string
	requestLogWorker    *worker.BackgroundWorker[*observabilitydomain.RequestLog]
	sessionUpdateWorker *worker.BackgroundWorker[sessionUpdateRequest]
	mcpGateway          MCPGateway
	mcpOAuthCallback    http.Handler
	shutdownCh          chan struct{}
	backgroundWG        sync.WaitGroup
	shutdownOnce        sync.Once
	proxyMu             sync.RWMutex
	proxyEnabled        bool
	proxyURL            string
	upstreamMu          sync.Mutex
	upstreamClients     map[upstreamClientOptions]*http.Client
}

func NewServer(routingService *routingapp.Service, sessionService *sessionapp.Service, addr string, opts Options) *Server {
	if addr == "" {
		addr = "127.0.0.1:18100"
	}
	server := &Server{
		routingService:   routingService,
		sessionService:   sessionService,
		sessionCache:     opts.SessionCache,
		tokenParserFor:   opts.TokenParserFor,
		retentionCleanup: opts.RetentionCleanup,
		requestLogSink:   opts.RequestLogSink,
		mcpGateway:       opts.MCPGateway,
		mcpOAuthCallback: opts.MCPOAuthCallback,
		addr:             addr,
		shutdownCh:       make(chan struct{}),
	}
	if server.requestLogSink != nil {
		server.requestLogWorker = worker.New[*observabilitydomain.RequestLog](worker.Config{
			Name:          "request_log",
			BufferSize:    requestLogBufferSize,
			BatchSize:     requestLogBatchSize,
			FlushInterval: requestLogFlushInterval,
			DropWhenFull:  true,
		}, server.requestLogSink)
		server.requestLogWorker.Start()
	}
	if server.sessionCache != nil {
		server.sessionUpdateWorker = worker.New[sessionUpdateRequest](worker.Config{
			Name:          "session_update",
			BufferSize:    sessionUpdateBufferSize,
			BatchSize:     sessionUpdateBatchSize,
			FlushInterval: sessionUpdateFlushInterval,
		}, newSessionUpdateProcessor(server.sessionCache))
		server.sessionUpdateWorker.Start()
	}
	server.startRequestLogRetentionTask()
	server.initProxyConfig()
	return server
}

func (s *Server) Start() error {
	s.reconcileSessionBindings()
	if warnings := s.validateConfig(); len(warnings) > 0 {
		log.Println("======== Provider 配置验证警告 ========")
		for _, warn := range warnings {
			log.Printf("⚠️  %s\n", warn)
		}
		log.Println("========================================")
	}
	gin.SetMode(gin.ReleaseMode)
	// 代理已记录请求和警告，避免 Gin 重复写访问日志。
	router := gin.New()
	router.Use(gin.Recovery())
	s.registerRoutes(router)
	listener, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	s.server = &http.Server{
		Addr:    s.addr,
		Handler: router,
	}
	s.listener = listener
	log.Printf("provider relay server listening on %s\n", s.addr)
	go func() {
		if err := s.server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("provider relay server error: %v\n", err)
		}
	}()
	return nil
}

func (s *Server) Stop() error {
	var err error
	if s.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = s.server.Shutdown(ctx)
		s.listener = nil
	}
	// 停止接收请求后再释放 MCP 会话和 stdio 子进程。
	if s.mcpGateway != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if closeErr := s.mcpGateway.Close(ctx); closeErr != nil {
			log.Printf("mcp gateway close: %v\n", closeErr)
		}
	}
	s.stopBackgroundWorkers()
	return err
}

func (s *Server) Addr() string {
	return s.addr
}
