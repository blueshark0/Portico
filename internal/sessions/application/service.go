package application

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"

	sessiondomain "portico/internal/sessions/domain"
	"portico/internal/shared/kernel"
)

type Repository interface {
	GetSessionProvider(platform, sessionID string) (kernel.ProviderID, error)
	BindSessionToProvider(platform, sessionID string, providerID kernel.ProviderID) error
	UpdateSessionSuccess(platform, sessionID string) error
	RecordSessionBackground(platform, sessionID string, background bool) error
	GetPlatformSessions(platform string) ([]sessiondomain.SessionBinding, error)
	GetRecentPlatformSessions(platform string, limit int) ([]sessiondomain.SessionBinding, error)
	ListSessionsBoundTo(platform string, providerIDs []kernel.ProviderID) ([]string, error)
	ListSessionsNotBoundTo(platform string, providerIDs []kernel.ProviderID) ([]string, error)
	UnbindSession(platform, sessionID string) error
	CleanExpiredSessions() error
}

type CacheInvalidator interface {
	InvalidateSession(platform, sessionID string)
	// 失效时必须推进 generation，防止在途请求用旧版本恢复绑定。
	InvalidateProviders(platform string, providerIDs []kernel.ProviderID)
}

type Service struct {
	repo           Repository
	sessionLocksMu sync.Mutex
	sessionLocks   map[[2]string]*sessionLock

	cachesMu sync.Mutex
	caches   []CacheInvalidator
}

type sessionLock struct {
	mu   sync.Mutex
	refs int
}

// LockSession 让版本校验、数据库操作和缓存更新与同一会话的解绑串行执行。
// 持有缓存锁时禁止申请会话锁。引用计数包含等待者，最后一个调用方释放后才移除锁。
func (s *Service) LockSession(platform, sessionID string) func() {
	key := [2]string{platform, sessionID}
	s.sessionLocksMu.Lock()
	if s.sessionLocks == nil {
		s.sessionLocks = make(map[[2]string]*sessionLock)
	}
	lock := s.sessionLocks[key]
	if lock == nil {
		lock = &sessionLock{}
		s.sessionLocks[key] = lock
	}
	lock.refs++
	s.sessionLocksMu.Unlock()
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		s.sessionLocksMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(s.sessionLocks, key)
		}
		s.sessionLocksMu.Unlock()
	}
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) GetSessionProvider(platform, sessionID string) (kernel.ProviderID, error) {
	return s.repo.GetSessionProvider(platform, sessionID)
}

func (s *Service) BindSessionToProvider(platform, sessionID string, providerID kernel.ProviderID) error {
	return s.repo.BindSessionToProvider(platform, sessionID, providerID)
}

func (s *Service) UpdateSessionSuccess(platform, sessionID string) error {
	return s.repo.UpdateSessionSuccess(platform, sessionID)
}

// RecordSessionBackground 只影响列表展示，后台请求不会隐藏已确认的主会话。
func (s *Service) RecordSessionBackground(platform, sessionID string, background bool) error {
	if sessionID == "" {
		return nil
	}
	unlock := s.LockSession(platform, sessionID)
	defer unlock()
	return s.repo.RecordSessionBackground(platform, sessionID, background)
}

func (s *Service) ListByPlatform(platform string) ([]sessiondomain.SessionBinding, error) {
	return s.repo.GetPlatformSessions(platform)
}

// 仪表盘无需聚合用量。每个平台最多取全局所需的条数，合并后再截断。
func (s *Service) ListRecent(limit int) ([]sessiondomain.SessionBinding, error) {
	if limit <= 0 {
		limit = 5
	}
	limit = min(limit, 50)
	bindings := make([]sessiondomain.SessionBinding, 0)
	for _, platform := range kernel.AllPlatforms() {
		items, err := s.repo.GetRecentPlatformSessions(platform.String(), limit)
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, items...)
	}
	sort.Slice(bindings, func(i, j int) bool {
		a, b := bindings[i], bindings[j]
		if !a.LastSuccessAt.Equal(b.LastSuccessAt) {
			return a.LastSuccessAt.After(b.LastSuccessAt)
		}
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		return a.SessionID < b.SessionID
	})
	return bindings[:min(limit, len(bindings))], nil
}

func (s *Service) Unbind(platform, sessionID string) error {
	if platform == "" || sessionID == "" {
		return fmt.Errorf("平台和会话ID不能为空")
	}
	unlock := s.LockSession(platform, sessionID)
	defer unlock()
	if err := s.repo.UnbindSession(platform, sessionID); err != nil {
		return err
	}
	s.invalidateCaches(platform, sessionID)
	return nil
}

// 续期写入有节流，数据库可能已清理仍在缓存中有效的绑定。
// 先按供应商清理缓存，再逐个持会话锁解绑。
func (s *Service) UnbindProviders(platform string, providerIDs []kernel.ProviderID) error {
	if platform == "" || len(providerIDs) == 0 {
		return nil
	}
	s.invalidateProviderCaches(platform, providerIDs)
	sessionIDs, err := s.repo.ListSessionsBoundTo(platform, providerIDs)
	if err != nil {
		return err
	}
	return s.unbindAll(platform, sessionIDs)
}

// 删除或归档操作已提交，解绑失败只记日志。供应商标识不会复用，
// 中继会在下次请求或启动对账时重新校验残留绑定。
func (s *Service) ProvidersRetired(platform kernel.Platform, providerIDs []kernel.ProviderID) {
	if err := s.UnbindProviders(platform.String(), providerIDs); err != nil {
		log.Printf("[WARN] 解除已退役供应商的会话绑定失败: platform=%s err=%v\n", platform, err)
	}
}

// ReconcileProviders 在启动时清理退役通知中断或升级迁移留下的悬空绑定。
func (s *Service) ReconcileProviders(platform string, live []kernel.ProviderID) error {
	if platform == "" {
		return nil
	}
	sessionIDs, err := s.repo.ListSessionsNotBoundTo(platform, live)
	if err != nil {
		return err
	}
	return s.unbindAll(platform, sessionIDs)
}

func (s *Service) unbindAll(platform string, sessionIDs []string) error {
	var errs []error
	for _, sessionID := range sessionIDs {
		if err := s.Unbind(platform, sessionID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) CleanExpiredSessions() error {
	return s.repo.CleanExpiredSessions()
}

func (s *Service) RegisterCache(cache CacheInvalidator) {
	if cache == nil {
		return
	}
	s.cachesMu.Lock()
	defer s.cachesMu.Unlock()
	s.caches = append(s.caches, cache)
}

func (s *Service) invalidateProviderCaches(platform string, providerIDs []kernel.ProviderID) {
	s.cachesMu.Lock()
	defer s.cachesMu.Unlock()
	for _, cache := range s.caches {
		if cache != nil {
			cache.InvalidateProviders(platform, providerIDs)
		}
	}
}

func (s *Service) invalidateCaches(platform, sessionID string) {
	s.cachesMu.Lock()
	defer s.cachesMu.Unlock()
	for _, cache := range s.caches {
		if cache != nil {
			cache.InvalidateSession(platform, sessionID)
		}
	}
}
