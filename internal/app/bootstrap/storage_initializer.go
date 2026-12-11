package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"

	configsyncinfra "portico/internal/configsync/infrastructure"
	mcpgatewayinfra "portico/internal/mcpgateway/infrastructure"
	observabilityinfra "portico/internal/observability/infrastructure"
	routinginfra "portico/internal/routing/infrastructure"
	sessionsinfra "portico/internal/sessions/infrastructure"
	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

type Initializer struct {
	dbDir       string
	initialized bool
	mu          sync.Mutex
}

func NewInitializer() *Initializer {
	dbDir, _ := storage.AppDataDir()
	return &Initializer{dbDir: dbDir}
}

func (i *Initializer) Initialize() error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.initialized {
		return nil
	}
	if err := os.MkdirAll(i.dbDir, 0o755); err != nil {
		return fmt.Errorf("创建数据库目录失败: %w", err)
	}
	if err := i.initConnections(); err != nil {
		return err
	}
	if err := i.ensureSchemas(); err != nil {
		_ = storage.CloseConnections()
		return err
	}
	if err := i.runMigrations(); err != nil {
		log.Printf("数据迁移警告: %v\n", err)
	}
	if err := i.initReadConnections(); err != nil {
		_ = storage.CloseConnections()
		return fmt.Errorf("初始化 request_log 只读连接失败: %w", err)
	}
	i.initialized = true
	return nil
}

func (i *Initializer) ensureSchemas() error {
	if err := routinginfra.NewSQLiteStore().EnsureSchema(); err != nil {
		return fmt.Errorf("初始化 app 配置表失败: %w", err)
	}
	if err := configsyncinfra.NewSQLiteStore().EnsureSchema(); err != nil {
		return fmt.Errorf("初始化同步配置表失败: %w", err)
	}
	if err := ensureRequestLogSchema(storage.RequestLogDBName); err != nil {
		return fmt.Errorf("初始化 request_log 表失败: %w", err)
	}
	if err := sessionsinfra.NewSQLiteRepository(storage.SessionDBName).EnsureSchema(); err != nil {
		return fmt.Errorf("初始化 session_provider_binding 表失败: %w", err)
	}
	if err := mcpgatewayinfra.NewSQLiteStore().EnsureSchema(); err != nil {
		return fmt.Errorf("初始化 mcp_servers 表失败: %w", err)
	}
	if err := observabilityinfra.NewCustomPriceStore().EnsureSchema(); err != nil {
		return fmt.Errorf("初始化 model_custom_prices 表失败: %w", err)
	}
	return nil
}

func (i *Initializer) runMigrations() error {
	requestLogDBPath, err := storage.AppDataPath("request_log.db")
	if err != nil {
		return err
	}
	store := routinginfra.NewSQLiteStore()
	// 早期版本的会话绑定存在 app.db 里，不再搬迁：绑定一小时即过期，那批数据早已失效；
	// 按位置的 SELECT * 还会把旧名称写进新表的供应商标识列。
	errs := []error{
		migrateLegacyTables(storage.CoreDBName, storage.RequestLogDBName, requestLogDBPath, "request_log"),
	}
	if err := routinginfra.NewLegacyImporter(store).EnsureImported(context.Background()); err != nil {
		errs = append(errs, fmt.Errorf("legacy config import: %w", err))
	}
	return errors.Join(errs...)
}

// startStartupMaintenance 在后台依次清理过期日志、回填尚未计算的费用与供应商标识。
// 费用回填要用组合根构建的定价服务（已加载自定义价格），所以由 Initialize 在构建完
// 服务后调用，而不是在建表时触发。
func startStartupMaintenance(pricing *modelpricing.Service) {
	go func() {
		if err := observabilityinfra.CleanupOldRequestLogs(observabilityinfra.RequestLogRetentionDays); err != nil {
			log.Printf("启动维护警告: %v\n", err)
		}
		if err := observabilityinfra.RunRequestLogCostMaintenance(pricing); err != nil {
			log.Printf("费用回填警告: %v\n", err)
		}
		if err := observabilityinfra.RunRequestLogProviderMaintenance(); err != nil {
			log.Printf("供应商标识回填警告: %v\n", err)
		}
	}()
}
