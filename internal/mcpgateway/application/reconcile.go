package application

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"portico/internal/mcpgateway/domain"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Start 启动 reconciler goroutine；连接异步进行，不阻塞应用启动。
func (a *Aggregator) Start(ctx context.Context) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.reconcileLoop(ctx)
	}()
	a.NotifyChanged()
}

// NotifyChanged 配置变更后触发一次同步（非阻塞，连续变更自动合并）。
func (a *Aggregator) NotifyChanged() {
	select {
	case a.syncCh <- struct{}{}:
	default:
	}
}

// Sync 同步执行一次 reconciling，供测试直接调用。
func (a *Aggregator) Sync(ctx context.Context) error {
	return a.syncOnce(ctx)
}

func (a *Aggregator) reconcileLoop(ctx context.Context) {
	var retryTimer *time.Timer
	var retryC <-chan time.Time
	defer func() {
		if retryTimer != nil {
			retryTimer.Stop()
		}
	}()
	var syncErrorDelay time.Duration

	for {
		select {
		case <-ctx.Done():
			return
		case <-a.stopCh:
			return
		case <-a.syncCh:
		case <-retryC: // 仅失败重连或同步失败重试时启用
		}

		if err := a.syncOnce(ctx); err != nil {
			log.Printf("mcpgateway: sync: %v", err)
			// 数据库暂时不可用不能热循环，也不能永久睡着；成功后清零退避。
			if syncErrorDelay == 0 {
				syncErrorDelay = reconcileErrorInitialDelay
			} else {
				syncErrorDelay *= 2
				if syncErrorDelay > reconcileErrorMaxDelay {
					syncErrorDelay = reconcileErrorMaxDelay
				}
			}
			retryC = resetReconcileTimer(&retryTimer, syncErrorDelay)
			continue
		}
		syncErrorDelay = 0

		if delay, ok := a.nextRetryDelay(); ok {
			retryC = resetReconcileTimer(&retryTimer, delay)
		} else {
			retryC = stopReconcileTimer(&retryTimer)
		}
	}
}

// nextRetryDelay 返回最早一个失败上游的等待时间；没有失败重试时返回 false。
// 只读内存状态，不访问 repo。
func (a *Aggregator) nextRetryDelay() (time.Duration, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	var earliest time.Time
	for _, up := range a.ups {
		if up.state != StateFailed || up.nextRetry.IsZero() {
			continue
		}
		if earliest.IsZero() || up.nextRetry.Before(earliest) {
			earliest = up.nextRetry
		}
	}
	if earliest.IsZero() {
		return 0, false
	}
	delay := earliest.Sub(a.now())
	if delay < 0 {
		delay = 0
	}
	return delay, true
}

// resetReconcileTimer 只由 reconciler goroutine 调用，避免并发 Reset 和 stale tick。
func resetReconcileTimer(timer **time.Timer, delay time.Duration) <-chan time.Time {
	if delay < 0 {
		delay = 0
	}
	if *timer == nil {
		*timer = time.NewTimer(delay)
		return (*timer).C
	}
	if !(*timer).Stop() {
		select {
		case <-(*timer).C:
		default:
		}
	}
	(*timer).Reset(delay)
	return (*timer).C
}

func stopReconcileTimer(timer **time.Timer) <-chan time.Time {
	if *timer != nil && !(*timer).Stop() {
		select {
		case <-(*timer).C:
		default:
		}
	}
	return nil
}

// syncOnce 以 repo 当前配置为基准做 diff：
// 消失 → 删除记录；禁用 → 保留记录置为 disabled 并摘除连接；
// 新增/指纹变化/disabled 重新启用/失败到期 → 发起连接。
func (a *Aggregator) syncOnce(ctx context.Context) error {
	a.mu.Lock()
	revision := a.configRevision
	a.mu.Unlock()
	servers, err := a.repo.List(ctx)
	if err != nil {
		return err
	}
	desired := make(map[int64]domain.McpServer, len(servers))
	disabled := make(map[int64]domain.McpServer)
	for _, srv := range servers {
		if srv.Enabled {
			desired[srv.ID] = srv
		} else {
			disabled[srv.ID] = srv
		}
	}

	type connectJob struct {
		cfg domain.McpServer
		gen int64
	}
	var jobs []connectJob

	a.mu.Lock()
	if a.closed || revision != a.configRevision {
		a.mu.Unlock()
		return nil // invalidate 已唤醒下一轮，不能再发布旧配置
	}
	for id, cfg := range a.shared {
		desired[id] = cfg
	}
	for id, b := range a.bound {
		desired[id] = b.config
	}
	for id, up := range a.ups {
		cfg, ok := desired[id]
		if ok {
			if up.fingerprint != cfg.Fingerprint() {
				a.teardownLocked(id) // 配置变更：整段重建
			}
			continue
		}
		if cfg, isDisabled := disabled[id]; isDisabled {
			a.disableLocked(up)
			up.cfg = cfg
			up.fingerprint = cfg.Fingerprint()
			continue
		}
		a.teardownLocked(id) // 已删除
	}
	a.flushCatalogLocked()
	for id, cfg := range desired {
		up, ok := a.ups[id]
		if !ok {
			up = &upstream{cfg: cfg, fingerprint: cfg.Fingerprint(), state: StateConnecting}
			a.ups[id] = up
		} else {
			retryDue := up.state == StateFailed && !a.now().Before(up.nextRetry)
			if up.state != StateDisabled && !retryDue {
				continue
			}
			up.state = StateConnecting
			up.err = ""
		}
		a.genSeq++
		up.generation = a.genSeq
		// wg.Add 收敛进锁内：Close 置 closed 后才会 wg.Wait，此后不再有新 Add，
		// 避免 WaitGroup "Add 与 Wait 并发" 的误用。
		a.wg.Add(1)
		jobs = append(jobs, connectJob{cfg, up.generation})
	}
	a.mu.Unlock()

	for _, job := range jobs {
		go func() {
			defer a.wg.Done()
			a.connectAndRegister(job.cfg, job.gen)
		}()
	}
	return nil
}

// connectAndRegister 连接上游并注册其全部工具；结果经锁内代际校验后落账。
func (a *Aggregator) connectAndRegister(cfg domain.McpServer, gen int64) {
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()

	session, err := a.connect(ctx, cfg)
	if err != nil {
		a.finishConnect(cfg.ID, gen, nil, nil, fmt.Errorf("连接失败: %w", err))
		return
	}
	var tools []*mcp.Tool
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			_ = session.Close()
			a.finishConnect(cfg.ID, gen, nil, nil, fmt.Errorf("获取工具列表失败: %w", err))
			return
		}
		tools = append(tools, tool)
	}
	a.finishConnect(cfg.ID, gen, session, tools, nil)
}

func (a *Aggregator) finishConnect(id int64, gen int64, session UpstreamSession, tools []*mcp.Tool, connErr error) {
	a.mu.Lock()
	up, ok := a.ups[id]
	if !ok || up.generation != gen || a.closed {
		// 连接期间配置已变更/禁用/删除，或网关正在关闭，这批结果作废
		a.mu.Unlock()
		if session != nil {
			_ = session.Close()
		}
		return
	}
	connErr = diagnosticError(id, connErr)
	if errors.Is(connErr, ErrAuthorizationRequired) {
		// 不设 nextRetry：reconciler 只重试 failed 态，这里会一直停到用户授权
		// （Reconnect）或配置变更为止。
		up.state = StateNeedsAuth
		up.err = authorizationRequiredDetail(connErr)
		up.backoffIdx = 0
		up.nextRetry = time.Time{}
		name := up.cfg.Name
		a.mu.Unlock()
		log.Printf("mcpgateway: 上游 %q 需要 OAuth 授权: %v", name, connErr)
		return
	}
	if connErr != nil {
		up.state = StateFailed
		up.err = connErr.Error()
		up.nextRetry = a.now().Add(backoffSteps[min(up.backoffIdx, len(backoffSteps)-1)])
		up.backoffIdx++
		name := up.cfg.Name
		a.mu.Unlock()
		log.Printf("mcpgateway: 上游 %q 连接失败: %v", name, connErr)
		// connect 是异步的；本轮 syncOnce 可能早已结束，必须唤醒 loop
		// 让它根据刚落账的 nextRetry 安装重试 timer。
		a.NotifyChanged()
		return
	}

	up.session = session
	up.state = StateConnected
	up.err = ""
	up.backoffIdx = 0
	a.registerToolsLocked(up, tools)
	a.updateCatalogLocked()
	total := len(a.tools)
	registered := len(up.toolNames)
	name := up.cfg.Name
	a.mu.Unlock()
	if total > maxCallToolTools {
		log.Printf("mcpgateway: 聚合工具数 %d 超过 %d，Codex 客户端 tools/list 将整体失败", total, maxCallToolTools)
	}
	log.Printf("mcpgateway: 上游 %q 已连接，注册 %d 个工具", name, registered)
}

// markFailed 调用失败时把上游置为 failed 并摘除工具；仅当会话未被替换时生效。
func (a *Aggregator) markFailed(serverID int64, session UpstreamSession, callErr error) {
	a.mu.Lock()
	up, ok := a.ups[serverID]
	if !ok || up.session != session {
		a.mu.Unlock()
		return
	}
	cfg := up.cfg
	a.detachLocked(up)
	a.flushCatalogLocked()
	up.session = nil
	name := cfg.Name
	callErr = diagnosticError(serverID, callErr)
	if errors.Is(callErr, ErrAuthorizationRequired) {
		// 令牌中途失效且无法刷新：重连也只会得到同样的结果，直接等用户授权。
		up.state = StateNeedsAuth
		up.err = authorizationRequiredDetail(callErr)
		up.nextRetry = time.Time{}
		a.mu.Unlock()
		log.Printf("mcpgateway: 上游 %q 的 OAuth 授权已失效，等待重新授权: %v", name, callErr)
		return
	}
	up.state = StateFailed
	up.err = callErr.Error()
	up.nextRetry = a.now().Add(backoffSteps[0])
	a.mu.Unlock()
	log.Printf("mcpgateway: 上游 %q 调用失败，转入重连: %v", name, callErr)
	a.NotifyChanged()
}

// Reconnect 丢弃某个上游的当前连接并立即重新连接（授权完成或凭证被清除后调用）。
func (a *Aggregator) Reconnect(id int64) {
	a.invalidate(id, false)
}

// 禁用时摘除连接但保留记录，Statuses 才能展示 disabled 态。
func (a *Aggregator) disableLocked(up *upstream) {
	if up.state != StateDisabled {
		a.detachLocked(up)
		up.cfg.Enabled = false
		up.state = StateDisabled
		up.err = ""
	}
}

// invalidate 在写操作返回前同步撤回工具，同时阻止较早的读库结果恢复该连接。
func (a *Aggregator) invalidate(id int64, disabled bool) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.configRevision++
	if up := a.ups[id]; disabled && up != nil {
		a.disableLocked(up)
	} else {
		a.teardownLocked(id)
	}
	a.flushCatalogLocked()
	a.mu.Unlock()
	a.NotifyChanged()
}

// onOAuthResult 交互授权结束时由 OAuthManager 回调：成功则重连，
// 失败则把原因挂到待授权的上游上供 UI 展示。
func (a *Aggregator) onOAuthResult(id int64, authErr error) {
	if authErr == nil {
		a.Reconnect(id)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if up := a.ups[id]; up != nil && up.state == StateNeedsAuth {
		up.err = authErr.Error()
	}
}

// 插件 URL、命令参数和远端错误可能含有私密配置。
func diagnosticError(id int64, err error) error {
	if id >= 0 || err == nil {
		return err
	}
	if errors.Is(err, ErrAuthorizationRequired) {
		return ErrAuthorizationRequired
	}
	return errors.New("plugin upstream unavailable")
}
