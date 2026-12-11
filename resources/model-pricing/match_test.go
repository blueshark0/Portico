package modelpricing

import (
	"math"
	"sync"
	"testing"
)

func newMatchTestService(t *testing.T) *Service {
	t.Helper()
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	// 覆盖层里的合成条目只用于本组用例；名字都以 zz- 开头，避免与内置表冲突。
	svc.mergeExternal(map[string]PricingEntry{
		"openrouter/z-ai/zz-glm-test":      {InputCostPerToken: 1, LiteLLMProvider: "openrouter"},
		"zai/zz-glm-test":                  {InputCostPerToken: 2, LiteLLMProvider: "zai"},
		"openrouter/vendor/zz-resold-only": {InputCostPerToken: 3, LiteLLMProvider: "openrouter"},
		"dashscope/zz-cheap":               {InputCostPerToken: 4, LiteLLMProvider: "dashscope"},
		"novita/zz-cheap":                  {InputCostPerToken: 5, LiteLLMProvider: "novita"},
		"zz-dated-model-20250101":          {InputCostPerToken: 6},
		"zz-free-override":                 {},
	})
	return svc
}

func TestResolveMatchKinds(t *testing.T) {
	svc := newMatchTestService(t)
	sonnet45 := svc.pricingMap["claude-sonnet-4-5"].InputCostPerToken

	tests := []struct {
		name  string
		model string
		kind  MatchKind
		key   string
		input float64
	}{
		{"精确命中", "claude-sonnet-4-5", MatchExact, "claude-sonnet-4-5", sonnet45},
		{"区域与 anthropic. 前缀", "us.anthropic.claude-sonnet-4-5", MatchExact, "claude-sonnet-4-5", sonnet45},
		{"原厂前缀条目算精确命中", "zz-glm-test", MatchExact, "zai/zz-glm-test", 2},
		{"大小写与分隔符差异", "ZZ_GLM_TEST", MatchExact, "zai/zz-glm-test", 2},
		{"只有第三方转售价时算估算", "zz-resold-only", MatchEstimated, "openrouter/vendor/zz-resold-only", 3},
		{"聚合平台排在其他转售方之后", "zz-cheap", MatchEstimated, "novita/zz-cheap", 5},
		{"未知日期后缀按基础条目估算", "claude-sonnet-4-5-20991231", MatchEstimated, "claude-sonnet-4-5", sonnet45},
		{"latest 后缀按原厂条目估算", "zz-glm-test-latest", MatchEstimated, "zai/zz-glm-test", 2},
		{"不带日期时按带日期的条目估算", "zz-dated-model", MatchEstimated, "zz-dated-model-20250101", 6},
		{"子串不再算匹配：foo1-model 不配 o1", "foo1-model", MatchNone, "", 0},
		{"highspeed 会改变价格，不剥离", "MiniMax-M2.7-highspeed", MatchNone, "", 0},
		{"不在价格表里", "kimi-for-coding", MatchNone, "", 0},
		{"覆盖文件里的 0 价照常生效", "zz-free-override", MatchExact, "zz-free-override", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := svc.CalculateCost(tt.model, UsageSnapshot{InputTokens: 1})
			if got.MatchKind != tt.kind || got.MatchedKey != tt.key {
				t.Fatalf("match = %s %q, want %s %q", got.MatchKind, got.MatchedKey, tt.kind, tt.key)
			}
			if got.HasPricing != (tt.kind != MatchNone) {
				t.Fatalf("HasPricing = %v for kind %s", got.HasPricing, tt.kind)
			}
			if math.Abs(got.TotalCost-tt.input) > 1e-15 {
				t.Fatalf("TotalCost = %g, want %g", got.TotalCost, tt.input)
			}
		})
	}
}

func TestStripNeutralSuffix(t *testing.T) {
	tests := map[string]string{
		"claude-sonnet-4-5-20250929":    "claude-sonnet-4-5",
		"gpt-4o-2024-08-06":             "gpt-4o",
		"gemini-2.5-pro-preview-05-06":  "gemini-2-5-pro",
		"deepseek-r1-0528":              "deepseek-r1",
		"anthropic.claude-3-haiku-v1:0": "anthropic-claude-3-haiku",
		"gemini-2.0-flash-exp":          "gemini-2-0-flash",
		"o1-latest":                     "o1",
		"MiniMax-M2.7-highspeed":        "minimax-m2-7-highspeed",
		"claude-opus-4-1-thinking":      "claude-opus-4-1-thinking",
		"deepseek-v3":                   "deepseek-v3",
		"glm-4.6":                       "glm-4-6",
		"20250929":                      "20250929",
	}
	for in, want := range tests {
		if got := stripNeutralSuffix(in); got != want {
			t.Errorf("stripNeutralSuffix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuiltinDropsUnpricedEntries(t *testing.T) {
	svc, err := NewService()
	if err != nil {
		t.Fatal(err)
	}
	for key, entry := range svc.builtin {
		if entry.InputCostPerToken <= 0 && entry.OutputCostPerToken <= 0 {
			t.Fatalf("内置表仍保留了无 token 单价的条目 %q", key)
		}
	}
}

func TestCustomPriceTakesPrecedenceAndInvalidatesCache(t *testing.T) {
	svc := newMatchTestService(t)
	usage := UsageSnapshot{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000, CacheCreateTokens: 1_000_000}

	// 先让未命中进入查找缓存，再设价：下一条必须立即按自定义价计。
	if got := svc.CalculateCost("kimi-for-coding", usage); got.MatchKind != MatchNone {
		t.Fatalf("初始 = %+v, want none", got)
	}
	zero := 0.0
	svc.SetCustomPrices([]CustomPrice{{Model: " Kimi-For-Coding ", CacheReadPerMTok: &zero, CacheWritePerMTok: &zero}})
	got := svc.CalculateCost("kimi-for-coding", usage)
	if got.MatchKind != MatchCustom || got.MatchedKey != "Kimi-For-Coding" || !got.HasPricing || got.TotalCost != 0 {
		t.Fatalf("设为 $0 后 = %+v, want custom priced at 0", got)
	}

	// 缓存价留空按输入价推算；自定义价优先于价格表。
	svc.SetCustomPrices([]CustomPrice{
		{Model: "kimi-for-coding", InputPerMTok: 2, OutputPerMTok: 8},
		{Model: "claude-sonnet-4-5", InputPerMTok: 1, OutputPerMTok: 1},
	})
	got = svc.CalculateCost("kimi-for-coding", usage)
	if want := 2 + 8 + 2*0.1 + 2*1.25; math.Abs(got.TotalCost-want) > 1e-9 {
		t.Fatalf("推算缓存价后 TotalCost = %g, want %g", got.TotalCost, want)
	}
	if got := svc.CalculateCost("claude-sonnet-4-5", UsageSnapshot{InputTokens: 1_000_000}); got.MatchKind != MatchCustom || got.TotalCost != 1 {
		t.Fatalf("自定义价应优先于价格表，got %+v", got)
	}

	svc.SetCustomPrices(nil)
	if got := svc.CalculateCost("kimi-for-coding", usage); got.MatchKind != MatchNone {
		t.Fatalf("删除自定义价后 = %+v, want none", got)
	}
}

func TestCalculateCostConcurrentWithCustomPrices(t *testing.T) {
	svc := newMatchTestService(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = svc.CalculateCost("kimi-for-coding", UsageSnapshot{InputTokens: 10})
				_ = svc.CalculateCost("zz-glm-test", UsageSnapshot{InputTokens: 10})
			}
		}()
	}
	for i := 0; i < 50; i++ {
		svc.SetCustomPrices([]CustomPrice{{Model: "kimi-for-coding", InputPerMTok: float64(i)}})
	}
	wg.Wait()
}
