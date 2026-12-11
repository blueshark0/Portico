package modelpricing

import "strings"

// CustomPrice 是用户为某个模型设置的价格，单位为美元 / 百万 token。
// 缓存价为 nil 时按输入价推算（读取 × 0.1、写入 × 1.25）；显式的 0 按 0 计。
type CustomPrice struct {
	Model             string
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheReadPerMTok  *float64
	CacheWritePerMTok *float64
}

const perMillion = 1_000_000

// customKey 让自定义价格按模型名不区分大小写、忽略首尾空白匹配。
func customKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

// SetCustomPrices 用给定列表整体替换自定义价格层，并清空查找缓存（含缓存的未命中），
// 下一条请求立即按新价格计价。
func (s *Service) SetCustomPrices(prices []CustomPrice) {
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
			entry.CacheReadInputTokenCost = entry.InputCostPerToken * 0.1
		}
		if price.CacheWritePerMTok != nil {
			entry.CacheCreationInputTokenCost = *price.CacheWritePerMTok / perMillion
		} else {
			entry.CacheCreationInputTokenCost = entry.InputCostPerToken * 1.25
		}
		layer[key] = entry
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.custom = layer
	s.lookupCache = make(map[string]pricingLookup)
}
