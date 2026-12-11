package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	observabilitydomain "portico/internal/observability/domain"
	modelpricing "portico/resources/model-pricing"
)

// syntheticPricingTable 生成 n 个合成条目，外加只在下载表里出现的 zz-downloaded-only。
func syntheticPricingTable(t *testing.T, n int) []byte {
	t.Helper()
	table := map[string]map[string]any{
		"zz-downloaded-only": {"input_cost_per_token": 0.000002, "output_cost_per_token": 0.000004, "litellm_provider": "openai"},
		"sample_spec":        {"max_tokens": "LEGACY", "input_cost_per_token": 0},
	}
	for i := 0; i < n; i++ {
		table[fmt.Sprintf("zz-dl-model-%d", i)] = map[string]any{"input_cost_per_token": 0.000001, "output_cost_per_token": 0.000002}
	}
	data, err := json.Marshal(table)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func newTestTableManager(t *testing.T, sources ...string) (*PricingTableManager, *modelpricing.Service, string) {
	t.Helper()
	pricing := newTestPricing(t)
	dir := filepath.Join(t.TempDir(), "model-pricing")
	m := newPricingTableManager(pricing, dir, sources, newPricingHTTPClient)
	m.minEntries = 10
	m.now = func() time.Time { return time.Date(2026, 12, 11, 8, 30, 0, 0, time.UTC) }
	return m, pricing, dir
}

func refreshCode(t *testing.T, err error) string {
	t.Helper()
	var refreshErr *observabilitydomain.PricingRefreshError
	if !errors.As(err, &refreshErr) {
		t.Fatalf("err = %v, want *PricingRefreshError", err)
	}
	return refreshErr.Code
}

func TestPricingTableRefreshFallsBackAndAppliesImmediately(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer failing.Close()
	table := syntheticPricingTable(t, 20)
	working := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(table)
	}))
	defer working.Close()

	m, pricing, dir := newTestTableManager(t, failing.URL, working.URL)
	usage := modelpricing.UsageSnapshot{InputTokens: 1_000_000}
	// 先让未命中进入查找缓存：换表后必须立即生效。
	if got := pricing.CalculateCost("zz-downloaded-only", usage); got.HasPricing {
		t.Fatalf("下载前不应有价格: %+v", got)
	}
	info, err := m.Refresh(context.Background(), "")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if info.Entries != 21 || info.SourceURL != working.URL || info.FetchedAt != "2026-12-11 08:30:00" || info.Stale {
		t.Fatalf("Info = %+v", info)
	}
	if got := pricing.CalculateCost("zz-downloaded-only", usage); got.MatchKind != modelpricing.MatchExact || got.TotalCost != 2 {
		t.Fatalf("换表后应立即按下载表计价: %+v", got)
	}
	saved, err := os.ReadFile(filepath.Join(dir, pricingTableFileName))
	if err != nil || string(saved) != string(table) {
		t.Fatalf("价格表应原样落盘: err=%v", err)
	}
	var meta pricingTableMeta
	metaData, _ := os.ReadFile(filepath.Join(dir, pricingTableMetaFileName))
	if err := json.Unmarshal(metaData, &meta); err != nil || meta.BuiltinSHA256 != modelpricing.BuiltinFingerprint() || meta.SHA256 == "" {
		t.Fatalf("元数据不完整: %+v err=%v", meta, err)
	}

	// 再次启动：从磁盘加载，结果一致。
	reloaded, reloadedPricing, _ := newTestTableManager(t)
	reloaded.dir = dir
	if err := reloaded.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := reloadedPricing.CalculateCost("zz-downloaded-only", usage); got.TotalCost != 2 {
		t.Fatalf("启动加载后应使用下载表: %+v", got)
	}
}

func TestPricingTableRefreshFailuresKeepCurrentTable(t *testing.T) {
	var body atomic.Value
	body.Store(syntheticPricingTable(t, 20))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body.Load().([]byte))
	}))
	defer server.Close()
	m, pricing, _ := newTestTableManager(t, server.URL)
	if _, err := m.Refresh(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	before := m.Info()

	for name, tc := range map[string]struct {
		body    []byte
		max     int64
		proxy   string
		wantErr string
	}{
		"不是 JSON":   {body: []byte("<html>oops</html>"), wantErr: observabilitydomain.PricingRefreshInvalid},
		"可用条目太少":    {body: syntheticPricingTable(t, 2), wantErr: observabilitydomain.PricingRefreshInvalid},
		"超过大小上限":    {body: syntheticPricingTable(t, 20), max: 64, wantErr: observabilitydomain.PricingRefreshTooLarge},
		"代理协议不支持":   {body: syntheticPricingTable(t, 20), proxy: "ftp://127.0.0.1:21", wantErr: observabilitydomain.PricingRefreshProxy},
		"代理地址缺少主机名": {body: syntheticPricingTable(t, 20), proxy: "socks5://", wantErr: observabilitydomain.PricingRefreshProxy},
	} {
		t.Run(name, func(t *testing.T) {
			body.Store(tc.body)
			m.maxBytes = pricingTableMaxBytes
			if tc.max > 0 {
				m.maxBytes = tc.max
			}
			_, err := m.Refresh(context.Background(), tc.proxy)
			if code := refreshCode(t, err); code != tc.wantErr {
				t.Fatalf("code = %s, want %s (err %v)", code, tc.wantErr, err)
			}
			if got := pricing.CalculateCost("zz-downloaded-only", modelpricing.UsageSnapshot{InputTokens: 1_000_000}); got.TotalCost != 2 {
				t.Fatalf("失败后应保留原价格表: %+v", got)
			}
			if after := m.Info(); *after != *before {
				t.Fatalf("失败后状态不应变化: %+v vs %+v", after, before)
			}
		})
	}
}

func TestPricingTableRefreshClassifiesHTTPFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	defer server.Close()
	m, _, _ := newTestTableManager(t, server.URL)
	if _, err := m.Refresh(context.Background(), ""); refreshCode(t, err) != observabilitydomain.PricingRefreshHTTPStatus {
		t.Fatalf("404 应归为 http_status: %v", err)
	}

	unreachable := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	unreachable.Close()
	m.sources = []string{unreachable.URL}
	if _, err := m.Refresh(context.Background(), ""); refreshCode(t, err) != observabilitydomain.PricingRefreshNetwork {
		t.Fatalf("连不上应归为 network: %v", err)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slow.Close()
	m.sources = []string{slow.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.Refresh(ctx, ""); refreshCode(t, err) != observabilitydomain.PricingRefreshTimeout {
		t.Fatalf("超时应归为 timeout: %v", err)
	}
}

func TestPricingTableRefreshRejectsConcurrentRuns(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	table := syntheticPricingTable(t, 20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-release
		_, _ = w.Write(table)
	}))
	defer server.Close()
	m, _, _ := newTestTableManager(t, server.URL)
	done := make(chan error, 1)
	go func() {
		_, err := m.Refresh(context.Background(), "")
		done <- err
	}()
	<-started
	if _, err := m.Refresh(context.Background(), ""); refreshCode(t, err) != observabilitydomain.PricingRefreshInProgress {
		t.Fatalf("并发更新应返回 in_progress: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("第一次更新应成功: %v", err)
	}
}

func TestPricingHTTPClientOnlyFollowsHTTPSRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer redirect.Close()
	client, err := newPricingHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fetchPricingTable(context.Background(), client, redirect.URL, pricingTableMaxBytes); err == nil {
		t.Fatal("跳转到 http 地址应被拒绝")
	}
	for _, proxy := range []string{"http://127.0.0.1:7890", "socks5h://127.0.0.1:1080", ""} {
		if _, err := newPricingHTTPClient(proxy); err != nil {
			t.Fatalf("代理 %q 应被接受: %v", proxy, err)
		}
	}
}

func TestPricingTableLoadIgnoresStaleOrCorruptDownloads(t *testing.T) {
	table := syntheticPricingTable(t, 20)
	write := func(t *testing.T, dir string, data []byte, meta pricingTableMeta) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		metaData, _ := json.Marshal(meta)
		if err := os.WriteFile(filepath.Join(dir, pricingTableFileName), data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, pricingTableMetaFileName), metaData, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	usage := modelpricing.UsageSnapshot{InputTokens: 1_000_000}

	t.Run("内置表变了：停用并标记过期", func(t *testing.T) {
		m, pricing, dir := newTestTableManager(t)
		write(t, dir, table, pricingTableMeta{Entries: 21, SHA256: "irrelevant", BuiltinSHA256: "an-older-builtin", FetchedAt: "2026-11-01 00:00:00"})
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		if info := m.Info(); info == nil || !info.Stale || info.Entries != 21 {
			t.Fatalf("应标记过期: %+v", info)
		}
		if got := pricing.CalculateCost("zz-downloaded-only", usage); got.HasPricing {
			t.Fatalf("过期的下载表不应生效: %+v", got)
		}
	})

	t.Run("校验和不符：忽略", func(t *testing.T) {
		m, pricing, dir := newTestTableManager(t)
		write(t, dir, table, pricingTableMeta{Entries: 21, SHA256: "mismatch", BuiltinSHA256: modelpricing.BuiltinFingerprint()})
		if err := m.Load(); err == nil {
			t.Fatal("校验和不符应报错")
		}
		if got := pricing.CalculateCost("zz-downloaded-only", usage); got.HasPricing || m.Info() != nil {
			t.Fatalf("损坏的下载表不应生效: %+v", got)
		}
	})

	t.Run("从未下载：无状态", func(t *testing.T) {
		m, _, _ := newTestTableManager(t)
		if err := m.Load(); err != nil || m.Info() != nil {
			t.Fatalf("Load = %v, Info = %+v", err, m.Info())
		}
	})
}
