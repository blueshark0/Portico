package modelpricing

import "strings"

// CustomPrice 的单位为美元 / 百万 token。缓存价留空时按输入价推算，显式填零表示免费。
type CustomPrice struct {
	Model             string
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheReadPerMTok  *float64
	CacheWritePerMTok *float64
}

const perMillion = 1_000_000

func customKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

// SetCustomPrices 整体替换自定义价格，旧的查找结果（包括未命中）立即失效。
func (s *Service) SetCustomPrices(prices []CustomPrice) {
	layer := customLayer(prices)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.custom = layer
	s.lookupCache = make(map[string]pricingLookup)
}

func customLayer(prices []CustomPrice) map[string]*PricingEntry {
	layer := make(map[string]*PricingEntry, len(prices))
	for _, price := range prices {
		key := customKey(price.Model)
		if key == "" {
			continue
		}
		entry := &PricingEntry{
			InputCostPerToken:  price.InputPerMTok / perMillion,
			OutputCostPerToken: price.OutputPerMTok / perMillion,
			customModel:        strings.TrimSpace(price.Model),
		}
		if price.CacheReadPerMTok != nil {
			entry.CacheReadInputTokenCost = *price.CacheReadPerMTok / perMillion
		} else {
			entry.CacheReadInputTokenCost = entry.InputCostPerToken * cacheReadFactor
		}
		if price.CacheWritePerMTok != nil {
			entry.CacheCreationInputTokenCost = *price.CacheWritePerMTok / perMillion
		} else {
			entry.CacheCreationInputTokenCost = entry.InputCostPerToken * cacheWriteFactor
		}
		layer[key] = entry
	}
	return layer
}
