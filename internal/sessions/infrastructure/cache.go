package infrastructure

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	sessionapp "portico/internal/sessions/application"
	"portico/internal/shared/kernel"

	lru "github.com/hashicorp/golang-lru/v2"
)

const (
	sessionCacheSize       = 1000
	sessionPersistInterval = 60 * time.Second
)

// sessionVisibility 是已经写入数据库的会话可见性（session_provider_binding.hidden）。
// 新绑定的条目总是 unknown；可见（主会话）是终态，后台会话只能被提升为可见。
type sessionVisibility uint8

const (
	sessionVisibilityUnknown sessionVisibility = iota
	sessionVisibilityVisible
	sessionVisibilityBackground
)

type sessionCacheEntry struct {
	providerID       kernel.ProviderID
	lastSuccessAt    time.Time
	lastPersistedAt  time.Time
	pendingPersistAt time.Time
	generation       uint64
	visibility       sessionVisibility
}

// Cache 的 entry 会被 gin 请求 goroutine、sessionUpdateWorker 后台 goroutine
// 与 Wails UI goroutine（Unbind→InvalidateSession）并发读写；lru.Cache 只保证
// 自身 Get/Add 线程安全，entry 字段的读改写必须由 mu 统一串行化。
// mu 只保护内存状态；数据库 I/O 在锁外执行，并通过 Service 的会话锁与解绑串行化。
type Cache struct {
	mu      sync.Mutex
	cache   *lru.Cache[string, *sessionCacheEntry]
	service *sessionapp.Service
}

func NewCache(service *sessionapp.Service) *Cache {
	cache, err := lru.New[string, *sessionCacheEntry](sessionCacheSize)
	if err != nil {
		log.Printf("[ERROR] 创建会话缓存失败: %v\n", err)
		return &Cache{service: service}
	}
	sc := &Cache{
		cache:   cache,
		service: service,
	}
	if service != nil {
		service.RegisterCache(sc)
	}
	return sc
}

func (sc *Cache) cacheKey(platform, sessionID string) string {
	return fmt.Sprintf("%s:%s", platform, sessionID)
}

func (sc *Cache) GetSessionProvider(platform, sessionID string) (kernel.ProviderID, error) {
	providerID, _, err := sc.GetSessionProviderSnapshot(platform, sessionID)
	return providerID, err
}

func (sc *Cache) GetSessionProviderSnapshot(platform, sessionID string) (kernel.ProviderID, uint64, error) {
	if sessionID == "" {
		return "", 0, nil
	}
	// Hits never wait for repository I/O, even for another session's write.
	sc.mu.Lock()
	providerID, generation, hit := sc.cachedProviderLocked(platform, sessionID)
	sc.mu.Unlock()
	if hit || sc.service == nil {
		return providerID, generation, nil
	}
	unlock := sc.service.LockSession(platform, sessionID)
	defer unlock()
	sc.mu.Lock()
	providerID, generation, hit = sc.cachedProviderLocked(platform, sessionID)
	sc.mu.Unlock()
	if hit {
		return providerID, generation, nil
	}
	providerID, err := sc.service.GetSessionProvider(platform, sessionID)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	// Direct invalidation or a success recorded during the query takes priority.
	currentProvider, currentGeneration, currentHit := sc.cachedProviderLocked(platform, sessionID)
	if currentGeneration != generation || currentHit {
		return currentProvider, currentGeneration, nil
	}
	if err != nil {
		return "", generation, err
	}
	if providerID != "" && sc.cache != nil {
		sc.cache.Add(sc.cacheKey(platform, sessionID), &sessionCacheEntry{
			providerID:    providerID,
			lastSuccessAt: time.Now(),
			generation:    generation,
		})
	}
	return providerID, generation, nil
}

func (sc *Cache) cachedProviderLocked(platform, sessionID string) (kernel.ProviderID, uint64, bool) {
	if sc.cache != nil {
		if entry, ok := sc.cache.Get(sc.cacheKey(platform, sessionID)); ok {
			if !sc.isExpired(platform, entry.lastSuccessAt) {
				return entry.providerID, entry.generation, true
			}
			entry.providerID = ""
			entry.lastSuccessAt = time.Time{}
			entry.lastPersistedAt = time.Time{}
			entry.pendingPersistAt = time.Time{}
			entry.visibility = sessionVisibilityUnknown
			return "", entry.generation, false
		}
	}
	return "", 0, false
}

func (sc *Cache) BindSessionToProvider(platform, sessionID string, providerID kernel.ProviderID) error {
	sc.mu.Lock()
	generation := sc.sessionGenerationLocked(platform, sessionID)
	sc.mu.Unlock()
	return sc.BindSessionToProviderGeneration(platform, sessionID, providerID, generation)
}

func (sc *Cache) BindSessionToProviderGeneration(platform, sessionID string, providerID kernel.ProviderID, generation uint64) error {
	if sessionID == "" || providerID == "" {
		return nil
	}
	if sc.service != nil {
		unlock := sc.service.LockSession(platform, sessionID)
		defer unlock()
	}
	if !sc.IsCurrentGeneration(platform, sessionID, generation) {
		return nil
	}
	var err error
	if sc.service != nil {
		err = sc.service.BindSessionToProvider(platform, sessionID, providerID)
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if !sc.isCurrentGenerationLocked(platform, sessionID, generation) {
		return err
	}
	if err != nil {
		return err
	}
	if sc.cache != nil {
		key := sc.cacheKey(platform, sessionID)
		now := time.Now()
		sc.cache.Add(key, &sessionCacheEntry{
			providerID:      providerID,
			lastSuccessAt:   now,
			lastPersistedAt: now,
			generation:      generation,
		})
	}
	return nil
}

func (sc *Cache) UpdateSessionSuccess(platform, sessionID string) error {
	sc.mu.Lock()
	generation := sc.sessionGenerationLocked(platform, sessionID)
	sc.mu.Unlock()
	return sc.UpdateSessionSuccessGeneration(platform, sessionID, generation)
}

func (sc *Cache) UpdateSessionSuccessGeneration(platform, sessionID string, generation uint64) error {
	if sessionID == "" {
		return nil
	}
	if sc.service != nil {
		unlock := sc.service.LockSession(platform, sessionID)
		defer unlock()
	}
	if !sc.IsCurrentGeneration(platform, sessionID, generation) {
		return nil
	}
	var err error
	if sc.service != nil {
		err = sc.service.UpdateSessionSuccess(platform, sessionID)
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if !sc.isCurrentGenerationLocked(platform, sessionID, generation) {
		return err
	}
	if err != nil {
		sc.clearPendingSessionSuccessLocked(platform, sessionID)
		return err
	}
	if sc.cache != nil {
		now := time.Now()
		key := sc.cacheKey(platform, sessionID)
		if entry, ok := sc.cache.Get(key); ok {
			entry.lastPersistedAt = now
			entry.pendingPersistAt = time.Time{}
		}
	}
	return nil
}

func (sc *Cache) RecordSessionSuccess(platform, sessionID string, providerID kernel.ProviderID) bool {
	sc.mu.Lock()
	generation := sc.sessionGenerationLocked(platform, sessionID)
	sc.mu.Unlock()
	_, persist := sc.RecordSessionSuccessGeneration(platform, sessionID, providerID, generation)
	return persist
}

// RecordSessionSuccessGeneration 分别返回 generation 是否仍有效、是否需要落盘。
// 展示状态等按请求更新的逻辑使用第一个返回值，不受持久化节流影响。
func (sc *Cache) RecordSessionSuccessGeneration(platform, sessionID string, providerID kernel.ProviderID, generation uint64) (bool, bool) {
	if sessionID == "" {
		return false, false
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.cache == nil {
		return true, true
	}
	if !sc.isCurrentGenerationLocked(platform, sessionID, generation) {
		return false, false
	}
	now := time.Now()
	key := sc.cacheKey(platform, sessionID)
	entry, ok := sc.cache.Get(key)
	if !ok || entry == nil {
		entry = &sessionCacheEntry{providerID: providerID, generation: generation}
		sc.cache.Add(key, entry)
	}
	if providerID != "" {
		entry.providerID = providerID
	}
	entry.lastSuccessAt = now

	referenceTime := entry.lastPersistedAt
	if entry.pendingPersistAt.After(referenceTime) {
		referenceTime = entry.pendingPersistAt
	}
	if !referenceTime.IsZero() && now.Sub(referenceTime) < sessionPersistInterval {
		return true, false
	}
	entry.pendingPersistAt = now
	return true, true
}

// RecordSessionBackground 记录会话可见性，并跳过不会改变数据库的写入：
// 已确认的主会话不会再被隐藏，后台会话再次收到后台请求也不变。旧实现在
// 每次 Codex 请求成功后都同步执行一次 UPDATE。
//
// 已知可见性挂在缓存条目上，与绑定同生共死：新绑定（数据库行以未分类插入）
// 会创建新条目，解绑/失效会推进 generation，LRU 淘汰后重新加载的条目为
// unknown，这些情况都会重新写一次库。
func (sc *Cache) RecordSessionBackground(platform, sessionID string, background bool, generation uint64) error {
	if sessionID == "" {
		return nil
	}
	sc.mu.Lock()
	known, current := sc.visibilityLocked(platform, sessionID, generation)
	sc.mu.Unlock()
	if !current {
		return nil
	}
	if known == sessionVisibilityVisible || (background && known == sessionVisibilityBackground) {
		return nil
	}
	if sc.service == nil {
		return nil
	}
	if err := sc.service.RecordSessionBackground(platform, sessionID, background); err != nil {
		return err
	}

	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.cache == nil || !sc.isCurrentGenerationLocked(platform, sessionID, generation) {
		return nil
	}
	entry, ok := sc.cache.Get(sc.cacheKey(platform, sessionID))
	if !ok || entry == nil || entry.providerID == "" {
		return nil
	}
	if !background {
		entry.visibility = sessionVisibilityVisible
	} else if entry.visibility != sessionVisibilityVisible {
		entry.visibility = sessionVisibilityBackground
	}
	return nil
}

// visibilityLocked 返回已知可见性以及 generation 是否仍然有效。条目缺失或
// 已过期时可见性为 unknown（需要写库）。
func (sc *Cache) visibilityLocked(platform, sessionID string, generation uint64) (sessionVisibility, bool) {
	if !sc.isCurrentGenerationLocked(platform, sessionID, generation) {
		return sessionVisibilityUnknown, false
	}
	if sc.cache == nil {
		return sessionVisibilityUnknown, true
	}
	entry, ok := sc.cache.Get(sc.cacheKey(platform, sessionID))
	if !ok || entry == nil || entry.providerID == "" || sc.isExpired(platform, entry.lastSuccessAt) {
		return sessionVisibilityUnknown, true
	}
	return entry.visibility, true
}

// InvalidateProviders 让该平台绑定到这些供应商的条目失效，语义与 InvalidateSession 相同。
func (sc *Cache) InvalidateProviders(platform string, providerIDs []kernel.ProviderID) {
	if len(providerIDs) == 0 {
		return
	}
	retired := make(map[kernel.ProviderID]struct{}, len(providerIDs))
	for _, id := range providerIDs {
		retired[id] = struct{}{}
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.cache == nil {
		return
	}
	prefix := platform + ":"
	for _, key := range sc.cache.Keys() {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		entry, ok := sc.cache.Peek(key)
		if !ok || entry == nil {
			continue
		}
		if _, hit := retired[entry.providerID]; hit {
			invalidateEntryLocked(entry)
		}
	}
}

func (sc *Cache) InvalidateSession(platform, sessionID string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.cache == nil {
		return
	}
	key := sc.cacheKey(platform, sessionID)
	entry, ok := sc.cache.Get(key)
	if !ok || entry == nil {
		sc.cache.Add(key, &sessionCacheEntry{generation: 1})
		return
	}
	invalidateEntryLocked(entry)
}

func invalidateEntryLocked(entry *sessionCacheEntry) {
	entry.generation++
	entry.providerID = ""
	entry.lastSuccessAt = time.Time{}
	entry.lastPersistedAt = time.Time{}
	entry.pendingPersistAt = time.Time{}
	entry.visibility = sessionVisibilityUnknown
}

func (sc *Cache) isExpired(platform string, lastSuccessAt time.Time) bool {
	timeout := kernel.Platform(platform).SessionTimeout()
	return time.Since(lastSuccessAt) > timeout
}

func (sc *Cache) ClearPendingSessionSuccess(platform, sessionID string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.clearPendingSessionSuccessLocked(platform, sessionID)
}

func (sc *Cache) clearPendingSessionSuccessLocked(platform, sessionID string) {
	if sc.cache == nil || sessionID == "" {
		return
	}
	key := sc.cacheKey(platform, sessionID)
	entry, ok := sc.cache.Get(key)
	if !ok || entry == nil {
		return
	}
	entry.pendingPersistAt = time.Time{}
}

func (sc *Cache) SessionGeneration(platform, sessionID string) uint64 {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.sessionGenerationLocked(platform, sessionID)
}

func (sc *Cache) sessionGenerationLocked(platform, sessionID string) uint64 {
	if sc.cache == nil || sessionID == "" {
		return 0
	}
	key := sc.cacheKey(platform, sessionID)
	if entry, ok := sc.cache.Get(key); ok && entry != nil {
		return entry.generation
	}
	return 0
}

func (sc *Cache) IsCurrentGeneration(platform, sessionID string, generation uint64) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.isCurrentGenerationLocked(platform, sessionID, generation)
}

func (sc *Cache) isCurrentGenerationLocked(platform, sessionID string, generation uint64) bool {
	if sc.cache == nil || sessionID == "" {
		return true
	}
	return sc.sessionGenerationLocked(platform, sessionID) == generation
}

func (sc *Cache) Stats() (size int, capacity int) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.cache == nil {
		return 0, 0
	}
	return sc.cache.Len(), sessionCacheSize
}
