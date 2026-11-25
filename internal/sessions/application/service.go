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
	// ListSessionsBoundTo 返回绑定到给定供应商之一的会话 ID。
	ListSessionsBoundTo(platform string, providerIDs []kernel.ProviderID) ([]string, error)
	// ListSessionsNotBoundTo 返回绑定的供应商不在给定集合内的会话 ID（悬空绑定）。
	ListSessionsNotBoundTo(platform string, providerIDs []kernel.ProviderID) ([]string, error)
	UnbindSession(platform, sessionID string) error
	CleanExpiredSessions() error
}

type CacheInvalidator interface {
	InvalidateSession(platform, sessionID string)
	// InvalidateProviders 让绑定到这些供应商的缓存条目失效并推进 generation：
	// 缓存命中不再返回它们，在途请求随后用旧 generation 写回的结果会被丢弃。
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

// LockSession serializes a cache's generation check, repository operation and
// publication with Unbind. Never acquire it while holding a cache mutex.
// Entries include waiters and are removed when the last caller releases them.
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

// RecordSessionBackground 只更新展示可见性，不改变路由绑定。仓储保证主会话
// 请求具有优先性：同一 session-id 的后台请求不能重新隐藏已确认的主会话。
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

// ListRecent 只返回绑定元数据，仪表盘不需要用量聚合。各平台由仓储只取最近 limit
// 条（可见性与过期规则不变），合并后再按全局顺序截断。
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

// UnbindProviders 解除绑定到这些供应商的全部会话，供应商被删除或归档时调用。
// 先让缓存失效，再逐个走 Unbind 复用会话锁协议。路由正确性不依赖这一步：
// 标识永不复用，残留的绑定在下一次请求时解析失败，同样会被清理并回退默认供应商。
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

// ProvidersRetired 满足 routing 的 ProviderLifecycleSink：供应商被删除或归档并落库后，
// 解除指向它们的会话绑定。失败只记日志——路由正确性由"标识不复用 + 使用时校验"保证，
// 残留绑定会在下一次请求或下次启动对账时清掉。
func (s *Service) ProvidersRetired(platform kernel.Platform, providerIDs []kernel.ProviderID) {
	if err := s.UnbindProviders(platform.String(), providerIDs); err != nil {
		log.Printf("[WARN] 解除已退役供应商的会话绑定失败: platform=%s err=%v\n", platform, err)
	}
}

// ReconcileProviders 解除绑定到 live 之外供应商的会话。启动时执行，收敛
// "供应商已删除、但进程在通知会话前退出"以及升级迁移留下的悬空绑定。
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
