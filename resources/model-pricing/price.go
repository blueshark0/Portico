package modelpricing

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
)

//go:embed model_prices_and_context_window.json
var pricingFile []byte

var (
	defaultOnce    sync.Once
	defaultService *Service
	defaultErr     error
	nameReplacer   = strings.NewReplacer("-", "", "_", "", ".", "", ":", "", "/", "", " ", "")
)

// Service 提供模型价格相关的计算能力。
//
// 价格分层合并，后者覆盖前者：内置表 < 下载表 < 覆盖文件 < 自定义价格。
// 内置表与下载表会剔除输入、输出单价都不大于 0 的条目（多为按次计费或占位条目，
// 拿来计 token 费用只会得到误导性的 $0）；覆盖文件与自定义价格里的 0 价按原样生效。
type Service struct {
	builtin    map[string]*PricingEntry
	downloaded map[string]*PricingEntry
	override   map[string]*PricingEntry
	custom     map[string]*PricingEntry // 键为 customKey(model)

	pricingMap  map[string]*PricingEntry // builtin < downloaded < override 合并结果
	normalized  map[string]string
	byTail      map[string][]string
	byStem      map[string][]string
	lookupCache map[string]pricingLookup

	ephemeral1h  map[string]float64
	longContexts map[string]LongContextPricing
	mu           sync.RWMutex
}

// PricingEntry 映射 JSON 内的字段。
type PricingEntry struct {
	InputCostPerToken                   float64 `json:"input_cost_per_token"`
	OutputCostPerToken                  float64 `json:"output_cost_per_token"`
	CacheCreationInputTokenCost         float64 `json:"cache_creation_input_token_cost"`
	CacheCreationInputTokenCostAbove1Hr float64 `json:"cache_creation_input_token_cost_above_1hr"`
	CacheCreationInputTokenCostAbove200 float64 `json:"cache_creation_input_token_cost_above_200k_tokens"`
	CacheReadInputTokenCost             float64 `json:"cache_read_input_token_cost"`
	InputCostPerTokenAbove200k          float64 `json:"input_cost_per_token_above_200k_tokens"`
	InputCostPerTokenAbove128k          float64 `json:"input_cost_per_token_above_128k_tokens"`
	OutputCostPerTokenAbove200k         float64 `json:"output_cost_per_token_above_200k_tokens"`
	LiteLLMProvider                     string  `json:"litellm_provider"`

	customModel string // 自定义价格的原始模型名，仅自定义层使用
}

// UsageSnapshot 描述一次请求的 token 用量。
type UsageSnapshot struct {
	InputTokens       int
	OutputTokens      int
	CacheCreateTokens int
	CacheReadTokens   int
	CacheCreation     *CacheCreationDetail
	IsFast            bool
}

// CacheCreationDetail 细分缓存创建 tokens。
type CacheCreationDetail struct {
	Ephemeral5mTokens int
	Ephemeral1hTokens int
}

// CostBreakdown 表示一次费用计算的结果。
type CostBreakdown struct {
	InputCost       float64 `json:"input_cost"`
	OutputCost      float64 `json:"output_cost"`
	CacheCreateCost float64 `json:"cache_create_cost"`
	CacheReadCost   float64 `json:"cache_read_cost"`
	Ephemeral5mCost float64 `json:"ephemeral_5m_cost"`
	Ephemeral1hCost float64 `json:"ephemeral_1h_cost"`
	TotalCost       float64 `json:"total_cost"`
	HasPricing      bool    `json:"has_pricing"`
	IsLongContext   bool    `json:"is_long_context"`
	// MatchKind 说明价格来源；MatchedKey 是命中的价格表条目或自定义模型名。
	MatchKind  MatchKind `json:"match_kind"`
	MatchedKey string    `json:"matched_key"`
}

// LongContextPricing 描述 1M 上下文模型的单价。
type LongContextPricing struct {
	Input  float64
	Output float64
}

// DefaultService 返回单例。
func DefaultService() (*Service, error) {
	defaultOnce.Do(func() {
		defaultService, defaultErr = NewService()
	})
	return defaultService, defaultErr
}

// NewService 从嵌入的 JSON 创建服务实例。
func NewService() (*Service, error) {
	builtin, err := parseTable(pricingFile, true)
	if err != nil {
		return nil, fmt.Errorf("parse pricing file: %w", err)
	}
	svc := &Service{
		builtin:      builtin,
		override:     map[string]*PricingEntry{},
		custom:       map[string]*PricingEntry{},
		ephemeral1h:  buildEphemeral1hPricing(),
		longContexts: buildLongContextPricing(),
	}
	svc.rebuildLocked()
	return svc, nil
}

// parseTable 解析 LiteLLM 格式的价格表。dropUnpriced 时剔除输入、输出单价都不大于 0 的条目。
// LiteLLM 表里还有 sample_spec 等非价格条目，字段对不上时按缺省值处理，不会报错。
func parseTable(data []byte, dropUnpriced bool) (map[string]*PricingEntry, error) {
	raw := make(map[string]json.RawMessage)
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	table := make(map[string]*PricingEntry, len(raw))
	for key, value := range raw {
		var item PricingEntry
		if err := json.Unmarshal(value, &item); err != nil {
			continue
		}
		if dropUnpriced && item.InputCostPerToken <= 0 && item.OutputCostPerToken <= 0 {
			continue
		}
		ensureCachePricing(&item)
		table[key] = &item
	}
	return table, nil
}

// rebuildLocked 合并各层价格表并重建索引。调用方必须持有 s.mu 的写锁。
func (s *Service) rebuildLocked() {
	merged := make(map[string]*PricingEntry, len(s.builtin)+len(s.downloaded)+len(s.override))
	for _, layer := range []map[string]*PricingEntry{s.builtin, s.downloaded, s.override} {
		for key, entry := range layer {
			merged[key] = entry
		}
	}
	s.pricingMap = merged
	s.rebuildIndexesLocked()
}

// CalculateCost 根据模型与 token 用量返回费用明细（美元）。
func (s *Service) CalculateCost(model string, usage UsageSnapshot) CostBreakdown {
	if s == nil || model == "" {
		return CostBreakdown{}
	}
	lookup := s.lookup(model)
	breakdown := CostBreakdown{MatchKind: lookup.kind, MatchedKey: lookup.key}
	entry := lookup.entry
	longTier, longKey, useLong := s.longContextTier(model, usage)
	if entry == nil {
		if !useLong {
			breakdown.MatchKind = MatchNone
			breakdown.MatchedKey = ""
			return breakdown
		}
		// 价格表里没有这个 [1m] 模型，但长上下文单价可用：按长上下文价估算。
		breakdown.MatchKind = MatchEstimated
		breakdown.MatchedKey = longKey
		entry = &PricingEntry{}
	}
	if useLong {
		breakdown.IsLongContext = true
		breakdown.InputCost = float64(usage.InputTokens) * longTier.Input
		breakdown.OutputCost = float64(usage.OutputTokens) * longTier.Output
	} else {
		breakdown.InputCost = float64(usage.InputTokens) * entry.InputCostPerToken
		breakdown.OutputCost = float64(usage.OutputTokens) * entry.OutputCostPerToken
	}
	cacheCreateTokens, cache1hTokens := resolveCacheTokens(usage)
	cache5mCost := float64(cacheCreateTokens) * entry.CacheCreationInputTokenCost
	cache1hCost := float64(cache1hTokens) * s.getEphemeral1hPricing(model)
	breakdown.Ephemeral5mCost = cache5mCost
	breakdown.Ephemeral1hCost = cache1hCost
	breakdown.CacheCreateCost = cache5mCost + cache1hCost
	breakdown.CacheReadCost = float64(usage.CacheReadTokens) * entry.CacheReadInputTokenCost
	breakdown.TotalCost = breakdown.InputCost + breakdown.OutputCost + breakdown.CacheCreateCost + breakdown.CacheReadCost
	if usage.IsFast {
		applyCostMultiplier(&breakdown, 2)
	}
	breakdown.HasPricing = breakdown.MatchKind != MatchNone
	return breakdown
}

func applyCostMultiplier(breakdown *CostBreakdown, multiplier float64) {
	if breakdown == nil || multiplier == 1 {
		return
	}
	breakdown.InputCost *= multiplier
	breakdown.OutputCost *= multiplier
	breakdown.CacheCreateCost *= multiplier
	breakdown.CacheReadCost *= multiplier
	breakdown.Ephemeral5mCost *= multiplier
	breakdown.Ephemeral1hCost *= multiplier
	breakdown.TotalCost *= multiplier
}

// lookup 返回模型的解析结果，命中与未命中都会缓存；价格表或自定义价格变化时缓存整体失效。
func (s *Service) lookup(model string) pricingLookup {
	if s == nil || model == "" {
		return pricingLookup{kind: MatchNone}
	}
	s.mu.RLock()
	cached, ok := s.lookupCache[model]
	s.mu.RUnlock()
	if ok {
		return cached
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, ok := s.lookupCache[model]; ok {
		return cached
	}
	if s.pricingMap == nil {
		s.rebuildLocked()
	}
	resolved := s.resolvePricingLocked(model)
	if s.lookupCache == nil {
		s.lookupCache = make(map[string]pricingLookup)
	}
	s.lookupCache[model] = resolved
	return resolved
}

func (s *Service) longContextTier(model string, usage UsageSnapshot) (LongContextPricing, string, bool) {
	totalInput := usage.InputTokens + usage.CacheCreateTokens + usage.CacheReadTokens
	if !strings.Contains(strings.ToLower(model), "[1m]") || totalInput <= 200000 || len(s.longContexts) == 0 {
		return LongContextPricing{}, "", false
	}
	if tier, ok := s.longContexts[model]; ok {
		return tier, model, true
	}
	keys := make([]string, 0, len(s.longContexts))
	for key := range s.longContexts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return s.longContexts[keys[0]], keys[0], true
}

func (s *Service) getEphemeral1hPricing(model string) float64 {
	if price, ok := s.ephemeral1h[model]; ok {
		return price
	}
	name := strings.ToLower(model)
	switch {
	case strings.Contains(name, "opus"):
		return 0.00003
	case strings.Contains(name, "sonnet"):
		return 0.000006
	case strings.Contains(name, "haiku"):
		return 0.0000016
	default:
		return 0
	}
}

func ensureCachePricing(entry *PricingEntry) {
	if entry == nil {
		return
	}
	if entry.CacheCreationInputTokenCost == 0 && entry.InputCostPerToken > 0 {
		entry.CacheCreationInputTokenCost = entry.InputCostPerToken * 1.25
	}
	if entry.CacheReadInputTokenCost == 0 && entry.InputCostPerToken > 0 {
		entry.CacheReadInputTokenCost = entry.InputCostPerToken * 0.1
	}
}

func stripRegionPrefix(name string) string {
	for _, prefix := range []string{"us.", "eu.", "apac."} {
		if strings.HasPrefix(strings.ToLower(name), prefix) {
			return name[len(prefix):]
		}
	}
	return name
}

func normalizeName(name string) string {
	return nameReplacer.Replace(strings.ToLower(name))
}

func resolveCacheTokens(usage UsageSnapshot) (fiveMin int, oneHour int) {
	if usage.CacheCreation == nil {
		return usage.CacheCreateTokens, 0
	}
	five := usage.CacheCreation.Ephemeral5mTokens
	one := usage.CacheCreation.Ephemeral1hTokens
	remaining := usage.CacheCreateTokens - five - one
	if remaining > 0 {
		five += remaining
	}
	if five < 0 {
		five = 0
	}
	if one < 0 {
		one = 0
	}
	return five, one
}

func buildEphemeral1hPricing() map[string]float64 {
	return map[string]float64{
		"claude-opus-4-1":            0.00003,
		"claude-opus-4-1-20250805":   0.00003,
		"claude-opus-4":              0.00003,
		"claude-opus-4-20250514":     0.00003,
		"claude-3-opus":              0.00003,
		"claude-3-opus-latest":       0.00003,
		"claude-3-opus-20240229":     0.00003,
		"claude-3-5-sonnet":          0.000006,
		"claude-3-5-sonnet-latest":   0.000006,
		"claude-3-5-sonnet-20241022": 0.000006,
		"claude-3-5-sonnet-20240620": 0.000006,
		"claude-3-sonnet":            0.000006,
		"claude-3-sonnet-20240307":   0.000006,
		"claude-sonnet-3":            0.000006,
		"claude-sonnet-3-5":          0.000006,
		"claude-sonnet-3-7":          0.000006,
		"claude-sonnet-4":            0.000006,
		"claude-sonnet-4-20250514":   0.000006,
		"claude-3-5-haiku":           0.0000016,
		"claude-3-5-haiku-latest":    0.0000016,
		"claude-3-5-haiku-20241022":  0.0000016,
		"claude-3-haiku":             0.0000016,
		"claude-3-haiku-20240307":    0.0000016,
		"claude-haiku-3":             0.0000016,
		"claude-haiku-3-5":           0.0000016,
	}
}

func buildLongContextPricing() map[string]LongContextPricing {
	return map[string]LongContextPricing{
		"claude-sonnet-4-20250514[1m]": {
			Input:  0.000006,
			Output: 0.0000225,
		},
	}
}

// NewServiceWithFile 创建服务并尝试加载外部定价文件。
// 先加载内置默认值，再从指定路径加载外部定价（外部优先级更高）。
func NewServiceWithFile(path string) (*Service, error) {
	svc, err := NewService()
	if err != nil {
		return nil, err
	}

	data, readErr := os.ReadFile(path)
	if readErr != nil {
		// 外部定价文件是可选的：不存在时静默用内置价；但权限等其他
		// 读取错误必须告警，否则用户自定义价格无声失效、极难排查。
		if !os.IsNotExist(readErr) {
			log.Printf("[model-pricing] 读取外部定价文件失败 (%s): %v\n", path, readErr)
		}
		return svc, nil
	}
	external, err := parseTable(data, false)
	if err != nil {
		log.Printf("[model-pricing] 解析外部定价文件失败 (%s)，已回退内置价格: %v\n", path, err)
		return svc, nil
	}
	svc.setOverride(external)
	return svc, nil
}

// mergeExternal 把外部条目并入覆盖层（同名覆盖），然后重建索引。
func (s *Service) mergeExternal(external map[string]PricingEntry) {
	entries := make(map[string]*PricingEntry, len(external))
	for key, item := range external {
		item := item
		ensureCachePricing(&item)
		entries[key] = &item
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.override == nil {
		s.override = map[string]*PricingEntry{}
	}
	for key, entry := range entries {
		s.override[key] = entry
	}
	s.rebuildLocked()
}

// setOverride 用外部文件的全部条目替换覆盖层。
func (s *Service) setOverride(entries map[string]*PricingEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.override = entries
	s.rebuildLocked()
}
