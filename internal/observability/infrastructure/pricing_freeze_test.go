package infrastructure

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

func setupFreezeTest(t *testing.T) (*SQLiteQueries, func(minutesAgo int) string) {
	t.Helper()
	db := openRequestLogTestDB(t, filepath.Join(t.TempDir(), "request_log.db"), 1, 1)
	if err := EnsureRequestLogTableWithDB(db); err != nil {
		t.Fatalf("EnsureRequestLogTableWithDB: %v", err)
	}
	now := time.Date(2026, time.March, 16, 12, 0, 0, 0, time.Local)
	setRangeTestClock(t, now)
	at := func(minutesAgo int) string {
		return now.Add(-time.Duration(minutesAgo) * time.Minute).UTC().Format(timeLayout)
	}
	return newSQLiteQueriesOn(storage.RequestLogDBName), at
}

// 费用在写入时冻结：之后设置或删除自定义价格都不改写历史记录。
func TestRequestCostsFreezeAtWriteTime(t *testing.T) {
	queries, at := setupFreezeTest(t)
	pricing := newTestPricing(t)
	writer := NewRequestLogWriter(pricing)
	write := func(entry observabilitydomain.RequestLog) {
		t.Helper()
		entry.Platform, entry.SessionID, entry.HttpCode = "claude", "s-1", 200
		if err := writer.ProcessSingle(&entry); err != nil {
			t.Fatalf("ProcessSingle: %v", err)
		}
	}

	// kimi-for-coding 主路径：先写一条让未命中进入查找缓存，再设价，下一条必须立即命中自定义价。
	write(observabilitydomain.RequestLog{Model: "kimi-for-coding", InputTokens: 1_000_000, CreatedAt: at(30)})
	pricing.SetCustomPrices([]modelpricing.CustomPrice{{Model: "kimi-for-coding", InputPerMTok: 2}})
	write(observabilitydomain.RequestLog{Model: "kimi-for-coding", InputTokens: 1_000_000, CreatedAt: at(20)})
	write(observabilitydomain.RequestLog{Model: "claude-sonnet-4-5-20991231", InputTokens: 1000, CreatedAt: at(10)})
	pricing.SetCustomPrices(nil)

	page, err := queries.ListRequestLogs("claude", "", "today", "all", "all", 1, 15)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("ListRequestLogs = %d items, err %v", len(page.Items), err)
	}
	estimated, custom, unpriced := page.Items[0], page.Items[1], page.Items[2]
	if unpriced.HasPricing || unpriced.PricingKind != "none" || unpriced.TotalCost != 0 || unpriced.CostTier != "" {
		t.Fatalf("设价前写入的记录应保持未定价: %+v", unpriced)
	}
	if !custom.HasPricing || custom.PricingKind != "custom" || custom.PricingKey != "kimi-for-coding" || math.Abs(custom.TotalCost-2) > 1e-9 {
		t.Fatalf("设价后写入的记录应按自定义价冻结（删价后也不变）: %+v", custom)
	}
	if estimated.PricingKind != "estimated" || estimated.PricingKey != "claude-sonnet-4-5" || estimated.TotalCost <= 0 {
		t.Fatalf("日期后缀模型应按基础条目估算: %+v", estimated)
	}

	stats, err := queries.StatsSince("claude", "", "today", "all", "all")
	if err != nil {
		t.Fatalf("StatsSince: %v", err)
	}
	if math.Abs(stats.CostTotal-(custom.TotalCost+estimated.TotalCost)) > 1e-9 {
		t.Fatalf("统计金额应为各行冻结金额之和: %v", stats.CostTotal)
	}
	if stats.UnpricedRequests != 1 || stats.EstimatedRequests != 1 {
		t.Fatalf("未定价/估算次数 = %d/%d, want 1/1", stats.UnpricedRequests, stats.EstimatedRequests)
	}

	usage, err := queries.SessionUsageForSessions("claude", []string{"s-1"})
	if err != nil {
		t.Fatalf("SessionUsageForSessions: %v", err)
	}
	if got := usage["s-1"]; got.PricedRequests != 2 || got.UnpricedRequests != 1 {
		t.Fatalf("会话已定价/未定价 = %d/%d, want 2/1", got.PricedRequests, got.UnpricedRequests)
	}
}

// 加列之前写入的已定价旧行没有计价来源；尚未计算费用的旧行由回填补上种类与条目。
func TestLegacyRowsPricingKind(t *testing.T) {
	queries, at := setupFreezeTest(t)
	db, err := storage.DB(storage.RequestLogDBName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO request_log (platform, model, input_tokens, total_cost, has_pricing, created_at)
		VALUES ('claude', 'legacy-priced', 10, 0.01, 1, ?), ('claude', 'gpt-4.1', 1000, NULL, NULL, ?)`, at(20), at(10)); err != nil {
		t.Fatal(err)
	}
	if err := backfillRequestLogCosts(db, newTestPricing(t)); err != nil {
		t.Fatalf("backfillRequestLogCosts: %v", err)
	}
	page, err := queries.ListRequestLogs("claude", "", "today", "all", "all", 1, 15)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("ListRequestLogs = %d items, err %v", len(page.Items), err)
	}
	backfilled, legacy := page.Items[0], page.Items[1]
	if !legacy.HasPricing || legacy.PricingKind != "" || legacy.TotalCost != 0.01 {
		t.Fatalf("已定价旧行应原样保留、不带计价来源: %+v", legacy)
	}
	if !backfilled.HasPricing || backfilled.PricingKind != "exact" || backfilled.PricingKey != "gpt-4.1" {
		t.Fatalf("回填应写入计价来源: %+v", backfilled)
	}
}

// 统计逐条累加冻结金额：[1m] 的 200k 档位只按单条请求判断，不会因聚合 token 而误用长上下文价。
func TestStatsSumFrozenLongContextCosts(t *testing.T) {
	queries, at := setupFreezeTest(t)
	writer := NewRequestLogWriter(newTestPricing(t))
	var rows float64
	for i := 0; i < 2; i++ {
		entry := observabilitydomain.RequestLog{Platform: "claude", Model: "claude-sonnet-4-20250514[1m]", HttpCode: 200, InputTokens: 150_000, CreatedAt: at(10 + i)}
		if err := writer.ProcessSingle(&entry); err != nil {
			t.Fatal(err)
		}
		rows += entry.TotalCost
	}
	stats, err := queries.StatsSince("claude", "", "today", "all", "all")
	if err != nil {
		t.Fatal(err)
	}
	if rows <= 0 || math.Abs(stats.CostTotal-rows) > 1e-9 {
		t.Fatalf("CostTotal = %v, want sum of rows %v", stats.CostTotal, rows)
	}
}
