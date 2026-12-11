package infrastructure

import (
	"context"
	"path/filepath"
	"testing"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/storage"
)

const customPriceTestDB = "test_custom_prices"

func openCustomPriceTestStore(t *testing.T) *CustomPriceStore {
	t.Helper()
	if err := storage.OpenConnection(storage.ConnectionConfig{
		Name:        customPriceTestDB,
		Driver:      "sqlite",
		DSN:         storage.SQLiteDSN(filepath.Join(t.TempDir(), "app.db")),
		MaxOpenConn: 1,
		MaxIdleConn: 1,
	}); err != nil {
		t.Fatalf("open test app database: %v", err)
	}
	t.Cleanup(func() { _ = storage.CloseConnection(customPriceTestDB) })
	store := NewCustomPriceStoreOn(customPriceTestDB)
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return store
}

func TestCustomPriceStoreUpsertListDelete(t *testing.T) {
	store := openCustomPriceTestStore(t)
	ctx := context.Background()
	zero := 0.0
	if err := store.Upsert(ctx, observabilitydomain.CustomPrice{Model: "Kimi-For-Coding", InputPerMTok: 1, CacheReadPerMTok: &zero}); err != nil {
		t.Fatal(err)
	}
	// 同一模型换个大小写再保存：覆盖原记录，名称以最后一次为准。
	if err := store.Upsert(ctx, observabilitydomain.CustomPrice{Model: " kimi-for-coding ", InputPerMTok: 2, OutputPerMTok: 8}); err != nil {
		t.Fatal(err)
	}
	if err := store.Upsert(ctx, observabilitydomain.CustomPrice{Model: "glm-5.1", InputPerMTok: 1.4, OutputPerMTok: 4.4, CacheReadPerMTok: &zero}); err != nil {
		t.Fatal(err)
	}
	prices, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(prices) != 2 || prices[0].Model != "glm-5.1" || prices[1].Model != "kimi-for-coding" {
		t.Fatalf("List = %+v, want glm-5.1 then kimi-for-coding", prices)
	}
	kimi := prices[1]
	if kimi.InputPerMTok != 2 || kimi.OutputPerMTok != 8 || kimi.CacheReadPerMTok != nil || kimi.CacheWritePerMTok != nil || kimi.UpdatedAt == "" {
		t.Fatalf("覆盖后的记录不对（留空的缓存价应为 nil）: %+v", kimi)
	}
	if glm := prices[0]; glm.CacheReadPerMTok == nil || *glm.CacheReadPerMTok != 0 {
		t.Fatalf("显式的 0 应原样保存: %+v", glm)
	}
	if err := store.Delete(ctx, "KIMI-FOR-CODING"); err != nil {
		t.Fatal(err)
	}
	if prices, err = store.List(ctx); err != nil || len(prices) != 1 {
		t.Fatalf("删除应不区分大小写: %+v, %v", prices, err)
	}
}

func TestPricingAttentionModelsCountsUnpricedAndEstimated(t *testing.T) {
	queries, at := setupFreezeTest(t)
	writer := NewRequestLogWriter(newTestPricing(t))
	for i, entry := range []observabilitydomain.RequestLog{
		{Model: "kimi-for-coding", InputTokens: 10},
		{Model: "kimi-for-coding", InputTokens: 10},
		{Model: "kimi-for-coding"}, // 没有 token 的失败请求不计
		{Model: "claude-sonnet-4-5-20991231", InputTokens: 10},
		{Model: "claude-sonnet-4-5", InputTokens: 10}, // 精确命中不在列
	} {
		entry.Platform, entry.HttpCode, entry.CreatedAt = "claude", 200, at(10+i)
		if err := writer.ProcessSingle(&entry); err != nil {
			t.Fatal(err)
		}
	}
	items, err := queries.PricingAttentionModels(30)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("PricingAttentionModels = %+v, want 2 models", items)
	}
	if items[0].Model != "kimi-for-coding" || items[0].Kind != "none" || items[0].Requests != 2 || items[0].PricingKey != "" {
		t.Fatalf("未定价模型统计不对: %+v", items[0])
	}
	if items[1].Model != "claude-sonnet-4-5-20991231" || items[1].Kind != "estimated" || items[1].PricingKey != "claude-sonnet-4-5" {
		t.Fatalf("估算模型统计不对: %+v", items[1])
	}
}
