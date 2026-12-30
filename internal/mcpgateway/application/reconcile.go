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

// Start 在后台建立上游连接，避免阻塞应用启动。
func (a *Aggregator) Start(ctx context.Context) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.reconcileLoop(ctx)
	}()
	a.NotifyChanged()
}

// NotifyChanged 不阻塞写入方，连续通知可合并。
func (a *Aggregator) NotifyChanged() {
	select {
	case a.syncCh <- struct{}{}:
	default:
	}
}

// Sync 等待本轮配置同步完成，新连接仍在后台建立。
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
		case <-retryC:
		}

		if err := a.syncOnce(ctx); err != nil {
			log.Printf("mcpgateway: sync: %v", err)
			// 数据库暂时不可用时退避重试，避免空转。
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

// 调度最早的重试只需读取内存状态，空闲时不轮询数据库。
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

// 只有同步循环可以重置计时器，以免并发消费旧信号。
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

// 合并数据库、共享插件与独立绑定的配置。已禁用的上游仍需出现在状态列表中。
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
		return nil // 配置已失效时不能恢复旧连接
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
				a.teardownLocked(id)
			}
			continue
		}
		if cfg, isDisabled := disabled[id]; isDisabled {
			a.disableLocked(up)
			up.cfg = cfg
			up.fingerprint = cfg.Fingerprint()
			continue
		}
		a.teardownLocked(id)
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
		// 持锁登记任务，避免 Close 开始等待后再添加任务。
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
		// 丢弃配置变更或关闭前发起的过期连接。
		a.mu.Unlock()
		if session != nil {
			_ = session.Close()
		}
		return
	}
	connErr = diagnosticError(id, connErr)
	if errors.Is(connErr, ErrAuthorizationRequired) {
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
		// 连接可能在本轮同步结束后才失败，需要唤醒同步循环安排重试。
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

// 只处理当前会话的错误。授权失效时等待用户，其余故障安排重连。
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

// Reconnect 撤回当前工具并通知后台重新同步上游。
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
