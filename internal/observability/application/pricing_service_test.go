package application

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	observabilitydomain "portico/internal/observability/domain"
	modelpricing "portico/resources/model-pricing"
)

type memoryStore struct {
	prices []observabilitydomain.CustomPrice
}

func (*memoryStore) SyncedOverrides(context.Context) (map[string]modelpricing.PricingEntry, error) {
	return nil, nil
}

func (m *memoryStore) List(context.Context) ([]observabilitydomain.CustomPrice, error) {
	return append([]observabilitydomain.CustomPrice(nil), m.prices...), nil
}

func (m *memoryStore) Upsert(_ context.Context, price observabilitydomain.CustomPrice) error {
	for i := range m.prices {
		if strings.EqualFold(m.prices[i].Model, price.Model) {
			m.prices[i] = price
			return nil
		}
	}
	m.prices = append(m.prices, price)
	return nil
}

func (m *memoryStore) Delete(_ context.Context, model string) error {
	kept := m.prices[:0]
	for _, price := range m.prices {
		if !strings.EqualFold(price.Model, model) {
			kept = append(kept, price)
		}
	}
	m.prices = kept
	return nil
}

type attentionStub []observabilitydomain.PricingAttentionModel

func (a attentionStub) PricingAttentionModels(int) ([]observabilitydomain.PricingAttentionModel, error) {
	return append([]observabilitydomain.PricingAttentionModel(nil), a...), nil
}

func newTestService(t *testing.T, attention attentionStub) (*PricingService, *modelpricing.Service, *memoryStore) {
	t.Helper()
	pricing, err := modelpricing.NewService()
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{}
	return NewPricingService(pricing, store, attention, nil), pricing, store
}

func TestSaveCustomPriceValidates(t *testing.T) {
	svc, _, store := newTestService(t, nil)
	nan, negative := math.NaN(), -1.0
	for name, price := range map[string]observabilitydomain.CustomPrice{
		"空模型名":    {Model: "  ", InputPerMTok: 1},
		"控制字符":    {Model: "bad\nmodel", InputPerMTok: 1},
		"超过上限":    {Model: "m", InputPerMTok: MaxPricePerMTok + 1},
		"缓存价为负":   {Model: "m", CacheReadPerMTok: &negative},
		"缓存价 NaN": {Model: "m", CacheWritePerMTok: &nan},
	} {
		if _, err := svc.SaveCustomPrice(context.Background(), price); !errors.Is(err, ErrInvalidCustomPrice) {
			t.Errorf("%s: err = %v, want ErrInvalidCustomPrice", name, err)
		}
	}
	if len(store.prices) != 0 {
		t.Fatalf("不合法的价格不应落库: %+v", store.prices)
	}
}

func TestSaveAndDeleteCustomPriceTakeEffectImmediately(t *testing.T) {
	svc, pricing, _ := newTestService(t, nil)
	ctx := context.Background()
	usage := modelpricing.UsageSnapshot{InputTokens: 1_000_000}
	if got := pricing.CalculateCost("kimi-for-coding", usage); got.HasPricing {
		t.Fatalf("初始应未定价: %+v", got)
	}
	saved, err := svc.SaveCustomPrice(ctx, observabilitydomain.CustomPrice{Model: " kimi-for-coding ", InputPerMTok: 2})
	if err != nil || saved.Model != "kimi-for-coding" {
		t.Fatalf("SaveCustomPrice = %+v, %v", saved, err)
	}
	if got := pricing.CalculateCost("kimi-for-coding", usage); got.MatchKind != modelpricing.MatchCustom || got.TotalCost != 2 {
		t.Fatalf("保存后应立即按自定义价计: %+v", got)
	}
	if err := svc.DeleteCustomPrice(ctx, "KIMI-FOR-CODING"); err != nil {
		t.Fatal(err)
	}
	if got := pricing.CalculateCost("kimi-for-coding", usage); got.HasPricing {
		t.Fatalf("删除后应回到未定价: %+v", got)
	}
}

func TestLoadCustomPricesAndAttentionCurrentKind(t *testing.T) {
	svc, _, store := newTestService(t, attentionStub{
		{Model: "kimi-for-coding", Kind: "none", Requests: 3},
		{Model: "MiniMax-M2.7-highspeed", Kind: "none", Requests: 1},
	})
	store.prices = []observabilitydomain.CustomPrice{{Model: "kimi-for-coding"}}
	if err := svc.LoadCustomPrices(context.Background()); err != nil {
		t.Fatal(err)
	}
	items, err := svc.ListAttentionModels(30)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].CurrentKind != "custom" || items[0].CurrentKey != "kimi-for-coding" {
		t.Fatalf("设过价的模型应显示新请求按自定义价: %+v", items[0])
	}
	if items[1].CurrentKind != "none" || items[1].CurrentKey != "" {
		t.Fatalf("仍未定价的模型: %+v", items[1])
	}
	if info := svc.TableInfo(); info.CustomPrices != 1 || info.BuiltinEntries == 0 {
		t.Fatalf("TableInfo = %+v", info)
	}
}

func TestSearchModelsReturnsPricesPerMillionTokens(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	results := svc.SearchModels("claude-sonnet-4-5", 5)
	if len(results) == 0 || results[0].Key != "claude-sonnet-4-5" {
		t.Fatalf("同名条目应排第一: %+v", results)
	}
	if first := results[0]; first.InputPerMTok != 3 || first.OutputPerMTok != 15 || first.CacheReadPerMTok != 0.3 {
		t.Fatalf("价格应换算为美元 / 百万 token: %+v", first)
	}
	if got := svc.SearchModels("   ", 5); len(got) != 0 {
		t.Fatalf("空查询不应返回结果: %+v", got)
	}
}

func TestCustomPriceMatchesFormPreview(t *testing.T) {
	data, err := os.ReadFile("testdata/model_price_at_limit.json")
	if err != nil {
		t.Fatal(err)
	}
	var candidate observabilitydomain.PricingCandidate
	if err := json.Unmarshal(data, &candidate); err != nil {
		t.Fatal(err)
	}
	if candidate.OutputPerMTok != MaxPricePerMTok {
		t.Fatalf("price limit = %v, want %v", MaxPricePerMTok, candidate.OutputPerMTok)
	}
	svc, pricing, _ := newTestService(t, nil)
	price := observabilitydomain.CustomPrice{
		Model:         candidate.Key,
		InputPerMTok:  candidate.InputPerMTok,
		OutputPerMTok: candidate.OutputPerMTok,
	}
	if _, err := svc.SaveCustomPrice(context.Background(), price); err != nil {
		t.Fatal(err)
	}
	cost := pricing.CalculateCost(price.Model, modelpricing.UsageSnapshot{CacheReadTokens: 1_000_000, CacheCreateTokens: 1_000_000})
	if math.Abs(cost.CacheReadCost-candidate.CacheReadPerMTok) > 1e-9 || math.Abs(cost.CacheCreateCost-candidate.CacheWritePerMTok) > 1e-9 {
		t.Fatalf("cache costs = %+v, want %+v", cost, candidate)
	}
}
