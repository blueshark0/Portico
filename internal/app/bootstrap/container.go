package bootstrap

import (
	"context"
	"io"
	"log"
	"os"
	"sync"
	"time"

	configsyncapp "portico/internal/configsync/application"
	configsyncinfra "portico/internal/configsync/infrastructure"
	relayhttp "portico/internal/interfaces/http/relay"
	facades "portico/internal/interfaces/wails"
	mcpgatewayapp "portico/internal/mcpgateway/application"
	mcpgatewayinfra "portico/internal/mcpgateway/infrastructure"
	observabilityapp "portico/internal/observability/application"
	observabilityinfra "portico/internal/observability/infrastructure"
	platformproxyapp "portico/internal/platformproxy/application"
	platformproxyinfra "portico/internal/platformproxy/infrastructure"
	routingapp "portico/internal/routing/application"
	routinginfra "portico/internal/routing/infrastructure"
	sessionapp "portico/internal/sessions/application"
	sessioninfra "portico/internal/sessions/infrastructure"
	"portico/internal/shared/kernel"
	"portico/internal/shared/logging"
	"portico/internal/shared/storage"
	skillsapp "portico/internal/skills/application"
	skillsinfra "portico/internal/skills/infrastructure"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/dock"
)

const defaultSessionCleanupInterval = 5 * time.Minute

// relayListenAddr 仅监听回环地址：绑定 0.0.0.0 会让同一局域网任意主机免费使用
// 已配置的付费 API key。端口固定，CLI 配置与 MCP OAuth 回调地址都依赖它。
const relayListenAddr = "127.0.0.1:18100"

type Container struct {
	skills             *skillsapp.Service
	stopSkills         context.CancelFunc
	logFile            io.WriteCloser
	relayServer        *relayhttp.Server
	cleanupRunner      *sessionapp.CleanupRunner
	routingFacade      *facades.RoutingFacade
	accountUsageFacade *facades.AccountUsageFacade
	syncFacade         *facades.ConfigSyncFacade
	sessionFacade      *facades.SessionFacade
	obsFacade          *facades.ObservabilityFacade
	pricingFacade      *facades.PricingFacade
	appLogFacade       *facades.AppLogFacade
	proxyFacade        *facades.PlatformProxyFacade
	mcpFacade          *facades.McpGatewayFacade
	mcpAggregator      *mcpgatewayapp.Aggregator
	dockService        *dock.DockService
	shutdownOnce       sync.Once
}

func Initialize(appVersion string) (*Container, error) {
	logFile := logging.Setup()
	if err := NewInitializer().Initialize(); err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		return nil, err
	}

	sessionRepo := sessioninfra.NewSQLiteRepository("")
	sessionService := sessionapp.NewService(sessionRepo)
	sessionMetadata := map[kernel.Platform]facades.SessionMetadataReader{
		kernel.PlatformClaude: sessioninfra.NewClaudeMetadataReader().ReadClaudeSessionMetadataBatch,
		kernel.PlatformCodex:  sessioninfra.ReadCodexSessionMetadataBatch,
	}
	routingService := routingapp.NewService(routinginfra.NewSQLiteStore())
	// 供应商被删除或归档并落库后（含 configsync 快照恢复），解除指向它们的会话绑定。
	routingService.RegisterProviderLifecycleSink(sessionService)
	accountUsageService := routingapp.NewAccountUsageService(
		routingService,
		routinginfra.NewKimiAccountUsageAdapter(),
	)
	// MCP 聚合网关需在 relay 之前构造，经 Options 注入并由 relay 挂载 /mcp。
	mcpStore := mcpgatewayinfra.NewSQLiteStore()
	// 上游 MCP 服务的 OAuth 回调落在 relay 上：端口固定，注册给授权服务器的
	// redirect_uri 才能保持稳定。
	mcpOAuth := mcpgatewayapp.NewOAuthManager(mcpStore, mcpgatewayapp.OAuthManagerOptions{
		RedirectURL: "http://" + relayListenAddr + relayhttp.MCPOAuthCallbackPath,
		AppVersion:  appVersion,
	})
	mcpAggregator := mcpgatewayapp.NewAggregator(mcpStore, mcpgatewayapp.AggregatorOptions{
		AppVersion: appVersion,
		OAuth:      mcpOAuth,
	})
	mcpService := mcpgatewayapp.NewService(mcpStore, mcpAggregator, mcpOAuth)
	// 唯一的定价服务：写入时计价、启动回填与自定义价格共用，费用随行冻结。
	// 会话页需要 request_log 的会话级聚合，与观测 facade、待补价模型列表共用同一查询实例。
	pricing := observabilityinfra.NewPricingService()
	// 手动更新过的价格表（下载层）同样要在第一条请求前装好；过期或损坏时只用内置表。
	pricingTables := observabilityinfra.NewPricingTableManager(pricing)
	if err := pricingTables.Load(); err != nil {
		log.Printf("加载下载的价格表失败，改用内置价格表: %v", err)
	}
	obsQueries := observabilityinfra.NewSQLiteQueries()
	pricingService := observabilityapp.NewPricingService(pricing, observabilityinfra.NewCustomPriceStore(), obsQueries, pricingTables)
	// 自定义价格必须在 relay 写入第一条日志、启动回填之前装好，否则这些请求会按价格表计价。
	if err := pricingService.LoadCustomPrices(context.Background()); err != nil {
		log.Printf("加载自定义模型价格失败: %v", err)
	}
	relayServer := relayhttp.NewServer(routingService, sessionService, relayListenAddr, relayhttp.Options{
		SessionCache:   sessioninfra.NewCache(sessionService),
		RequestLogSink: observabilityinfra.NewRequestLogWriter(pricing),
		TokenParserFor: func(platform kernel.Platform) relayhttp.TokenUsageParser {
			return observabilityinfra.GetTokenParser(platform)
		},
		RetentionCleanup: func() error {
			return observabilityinfra.CleanupOldRequestLogs(observabilityinfra.RequestLogRetentionDays)
		},
		MCPGateway:       mcpAggregator,
		MCPOAuthCallback: mcpOAuth.CallbackHandler(),
	})
	// 偏好保存（含 configsync 快照恢复）后由 application 层统一推送代理配置到 relay。
	routingService.RegisterProxyConfigSink(relayServer)
	platformProxyService := platformproxyapp.NewService(map[kernel.Platform]platformproxyapp.Manager{
		kernel.PlatformClaude: platformproxyinfra.NewClaudeManager(relayServer.Addr()),
		kernel.PlatformCodex:  platformproxyinfra.NewCodexManager(relayServer.Addr()),
		kernel.PlatformGemini: platformproxyinfra.NewGeminiManager(relayServer.Addr()),
	})
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	skillService := skillsapp.New(skillsinfra.Store{Home: home}, skillsinfra.Repository{}, func(client string) (bool, error) {
		status, err := platformProxyService.GetStatus(client)
		return status.Enabled, err
	})
	configSyncService := configsyncapp.NewService(
		configsyncinfra.NewSQLiteStore(),
		configsyncinfra.NewWebDAVClient(),
		routingService,
		appVersion,
	)

	// 路径失败时留空即可：reader 对不存在的文件返回空日志而非报错。
	appLogPath, _ := storage.AppDataPath("app.log")

	startStartupMaintenance(pricing)

	return &Container{
		skills:             skillService,
		logFile:            logFile,
		relayServer:        relayServer,
		cleanupRunner:      sessionapp.NewCleanupRunner(sessionService, defaultSessionCleanupInterval),
		routingFacade:      facades.NewRoutingFacade(routingService),
		accountUsageFacade: facades.NewAccountUsageFacade(accountUsageService),
		syncFacade:         facades.NewConfigSyncFacade(configSyncService),
		sessionFacade:      facades.NewSessionFacade(sessionService, obsQueries, sessionMetadata, routingService),
		obsFacade:          facades.NewObservabilityFacade(obsQueries, routingService),
		pricingFacade:      facades.NewPricingFacade(pricingService, routingService),
		appLogFacade:       facades.NewAppLogFacade(observabilityinfra.NewAppLogReader(appLogPath)),
		proxyFacade:        facades.NewPlatformProxyFacade(platformProxyService, skillService.Sync),
		mcpFacade:          facades.NewMcpGatewayFacade(mcpService, platformProxyService, "http://"+relayServer.Addr()+"/mcp"),
		mcpAggregator:      mcpAggregator,
		dockService:        dock.New(),
	}, nil
}

func (c *Container) ApplicationServices(extra ...application.Service) []application.Service {
	services := []application.Service{
		application.NewService(c.routingFacade),
		application.NewService(c.accountUsageFacade),
		application.NewService(c.syncFacade),
		application.NewService(c.sessionFacade),
		application.NewService(c.obsFacade),
		application.NewService(c.pricingFacade),
		application.NewService(c.appLogFacade),
		application.NewService(c.proxyFacade),
		application.NewService(facades.NewSkillsFacade(c.skills)),
		application.NewService(c.mcpFacade),
		application.NewService(c.dockService),
	}
	services = append(services, extra...)
	return services
}

func (c *Container) DockService() *dock.DockService {
	return c.dockService
}

func (c *Container) StartBackground() error {
	if c == nil {
		return nil
	}
	if err := c.relayServer.Start(); err != nil {
		return err
	}
	if c.skills != nil {
		ctx, cancel := context.WithCancel(context.Background())
		c.stopSkills = cancel
		go func() {
			if err := c.skills.Sync(); err != nil {
				log.Printf("Skills sync: %v", err)
			}
			tick := time.NewTicker(time.Hour)
			defer tick.Stop()
			for {
				c.skills.CheckDue(ctx)
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		}()
	}
	if c.cleanupRunner != nil {
		c.cleanupRunner.Start()
	}
	// relay 起监听后再启动 MCP 聚合器：Start 只起 reconciler goroutine，
	// 上游连接异步进行，不拖慢启动。
	if c.mcpAggregator != nil {
		c.mcpAggregator.Start(context.Background())
	}
	return nil
}

func (c *Container) Shutdown() {
	if c == nil {
		return
	}
	c.shutdownOnce.Do(func() {
		if c.stopSkills != nil {
			c.stopSkills()
		}
		if c.relayServer != nil {
			_ = c.relayServer.Stop()
		}
		if c.cleanupRunner != nil {
			c.cleanupRunner.Stop()
		}
		if err := storage.CloseConnections(); err != nil {
			log.Printf("关闭数据库连接失败: %v", err)
		}
		if c.logFile != nil {
			_ = c.logFile.Close()
		}
	})
}
