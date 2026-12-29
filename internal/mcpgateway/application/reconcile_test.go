package application

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"portico/internal/mcpgateway/domain"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func waitForRepoLists(t *testing.T, repo *fakeRepo, want int32) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if repo.listCalls.Load() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待 repo.List 次数达到 %d 超时，当前 %d", want, repo.listCalls.Load())
}

func TestReconcileLoopDoesNotPollIdleRepository(t *testing.T) {
	repo := &fakeRepo{}
	agg := newTestAggregator(t, repo, func(context.Context, domain.McpServer) (UpstreamSession, error) {
		return nil, errors.New("不应尝试连接")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agg.Start(ctx)
	waitForRepoLists(t, repo, 1)

	// 超过旧的 1s ticker 周期；没有失败上游时不应再访问 repo。
	time.Sleep(1300 * time.Millisecond)
	if got := repo.listCalls.Load(); got != 1 {
		t.Fatalf("空闲期间 repo.List 被调用 %d 次，want 1", got)
	}
}

func TestReconcileLoopRetriesLateConnectFailure(t *testing.T) {
	oldBackoff := backoffSteps
	backoffSteps = []time.Duration{50 * time.Millisecond}
	t.Cleanup(func() { backoffSteps = oldBackoff })

	repo := &fakeRepo{servers: []domain.McpServer{{ID: 1, Name: "fs", Type: domain.ServerTypeStdio, Command: "x", Enabled: true}}}
	var attempts atomic.Int32
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(releaseFirst)
		}
	}()

	agg := newTestAggregator(t, repo, func(context.Context, domain.McpServer) (UpstreamSession, error) {
		if attempts.Add(1) == 1 {
			close(firstStarted)
			<-releaseFirst
			return nil, errors.New("temporary connect failure")
		}
		return &fakeSession{tools: []*mcp.Tool{{Name: "t", InputSchema: objectSchema()}}}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agg.Start(ctx)

	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("首次连接未开始")
	}
	waitForRepoLists(t, repo, 1)
	// 让首轮 syncOnce 在连接仍处 connecting 时完成，确保后续失败是异步落账。
	time.Sleep(100 * time.Millisecond)
	released = true
	close(releaseFirst)

	// 不再人工调用 Sync/NotifyChanged；失败分支必须自己唤醒重试调度。
	waitForState(t, agg, 1, StateConnected)
	if got := attempts.Load(); got < 2 {
		t.Fatalf("自动重连次数 = %d, want >= 2", got)
	}
}

func TestReconcileLoopRetriesAfterRepositoryRecovery(t *testing.T) {
	repo := &fakeRepo{listErr: errors.New("temporary db failure")}
	agg := newTestAggregator(t, repo, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agg.Start(ctx)
	waitForRepoLists(t, repo, 1)

	repo.mu.Lock()
	repo.listErr = nil
	repo.mu.Unlock()
	// 首次同步失败后应按退避再次尝试，而不是永久等待下一次配置变更。
	waitForRepoLists(t, repo, 2)
}

// 在读库与加锁发布之间插入一次写操作，确定性模拟旧快照迟到。
type afterListRepo struct {
	*fakeRepo
	afterList func()
}

func (r afterListRepo) List(ctx context.Context) ([]domain.McpServer, error) {
	rows, err := r.fakeRepo.List(ctx)
	r.afterList()
	return rows, err
}

func TestLegacyRevocationPrecedesReconcile(t *testing.T) {
	for _, action := range []string{"disable", "save-disabled", "edit", "delete"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			cfg := domain.McpServer{ID: 1, Name: "legacy", Type: domain.ServerTypeStdio, Command: "old", Enabled: true}
			repo := &fakeRepo{servers: []domain.McpServer{cfg}}
			agg := newTestAggregator(t, repo, func(context.Context, domain.McpServer) (UpstreamSession, error) {
				return &fakeSession{tools: []*mcp.Tool{{Name: "echo", InputSchema: objectSchema()}}}, nil
			})
			svc := NewService(repo, agg, nil)
			if err := agg.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			waitForState(t, agg, 1, StateConnected)
			agg.repo = afterListRepo{repo, func() {
				var err error
				switch action {
				case "disable":
					err = svc.SetEnabled(ctx, 1, false)
				case "save-disabled":
					cfg.Enabled = false
					_, err = svc.Save(ctx, cfg)
				case "edit":
					cfg.Command = "new"
					_, err = svc.Save(ctx, cfg)
				case "delete":
					err = svc.Delete(ctx, 1)
				}
				if err != nil {
					t.Fatal(err)
				}
				if hasTool(agg, "legacy__echo") || len(agg.ToolCatalog()) > 0 {
					t.Fatal("写操作返回后仍保留旧工具")
				}
			}}
			if err := agg.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			if state := statusOf(agg, 1).State; state != "" && state != StateDisabled {
				t.Fatalf("迟到快照恢复了连接: %s", state)
			}
		})
	}
}
