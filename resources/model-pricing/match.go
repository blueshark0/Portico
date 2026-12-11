package modelpricing

import (
	"regexp"
	"sort"
	"strings"
)

// MatchKind 说明一次计价用的是哪种价格。
type MatchKind string

const (
	// MatchNone 没有找到价格，不计入金额。
	MatchNone MatchKind = "none"
	// MatchExact 精确命中价格表（含大小写/分隔符差异、区域前缀与第一方 provider 前缀）。
	MatchExact MatchKind = "exact"
	// MatchEstimated 按相近条目估算：去掉日期等中性后缀后命中，或只有第三方转售价。
	MatchEstimated MatchKind = "estimated"
	// MatchCustom 用户自定义价格。
	MatchCustom MatchKind = "custom"
)

// firstPartyProviders 是模型原厂（LiteLLM 的 litellm_provider 取值）。同名模型有多家
// 报价时原厂优先；只命中第三方转售价时结果标为估算。
var firstPartyProviders = map[string]bool{
	"anthropic":                 true,
	"openai":                    true,
	"text-completion-openai":    true,
	"gemini":                    true,
	"vertex_ai-language-models": true,
	"deepseek":                  true,
	"moonshot":                  true,
	"minimax":                   true,
	"zai":                       true,
	"xai":                       true,
	"mistral":                   true,
	"codestral":                 true,
	"cohere":                    true,
	"cohere_chat":               true,
}

// lowPriorityProviders 汇集了大量他家模型且常有 0 价或特价条目，同名候选里排在最后。
var lowPriorityProviders = map[string]bool{
	"dashscope":  true,
	"volcengine": true,
}

var (
	bedrockVersionSuffix = regexp.MustCompile(`(?i)-v\d+:\d+$`)
	trailingMarker       = regexp.MustCompile(`\[[^\]]*\]$`)
	tokenSeparators      = func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ':' || r == '@' || r == ' ' }
)

// pricingLookup 缓存一次完整的模型名解析，包括未命中结果。
type pricingLookup struct {
	entry *PricingEntry
	kind  MatchKind
	key   string
}

// rebuildIndexesLocked 按当前 pricingMap 重建规范化索引与同名候选索引，并清空查找缓存。
// 调用方必须持有 s.mu 的写锁；构造阶段尚无并发，可直接调用。
func (s *Service) rebuildIndexesLocked() {
	keys := make([]string, 0, len(s.pricingMap))
	for key := range s.pricingMap {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	s.normalized = make(map[string]string, len(keys))
	s.byTail = make(map[string][]string)
	s.byStem = make(map[string][]string)
	for _, key := range keys {
		norm := normalizeName(key)
		if _, exists := s.normalized[norm]; !exists {
			s.normalized[norm] = key
		}
		tail := lastSegment(key)
		tailNorm := normalizeName(tail)
		s.byTail[tailNorm] = append(s.byTail[tailNorm], key)
		if stem := stripNeutralSuffix(tail); stem != "" {
			if stemNorm := normalizeName(stem); stemNorm != tailNorm {
				s.byStem[stemNorm] = append(s.byStem[stemNorm], key)
			}
		}
	}
	for _, index := range []map[string][]string{s.byTail, s.byStem} {
		for norm, candidates := range index {
			s.sortCandidatesLocked(candidates)
			index[norm] = candidates
		}
	}
	s.lookupCache = make(map[string]pricingLookup)
}

// sortCandidatesLocked 让同名候选的排序稳定：原厂优先、不带前缀优先、前缀层级少的优先，最后按 key。
func (s *Service) sortCandidatesLocked(candidates []string) {
	sort.SliceStable(candidates, func(i, j int) bool {
		ri, rj := s.rankLocked(candidates[i]), s.rankLocked(candidates[j])
		if ri != rj {
			return ri < rj
		}
		si, sj := strings.Count(candidates[i], "/"), strings.Count(candidates[j], "/")
		if si != sj {
			return si < sj
		}
		return candidates[i] < candidates[j]
	})
}

// rankLocked：0 原厂，1 其他转售方，2 低优先级聚合平台。
func (s *Service) rankLocked(key string) int {
	provider := s.providerOfLocked(key)
	switch {
	case firstPartyProviders[provider]:
		return 0
	case lowPriorityProviders[provider]:
		return 2
	case provider == "" && !strings.Contains(key, "/"):
		// 没有 provider 信息的裸 key（多为覆盖文件里用户自己写的条目）视同原厂。
		return 0
	default:
		return 1
	}
}

func (s *Service) providerOfLocked(key string) string {
	if entry := s.pricingMap[key]; entry != nil && entry.LiteLLMProvider != "" {
		return strings.ToLower(entry.LiteLLMProvider)
	}
	if i := strings.Index(key, "/"); i > 0 {
		return strings.ToLower(key[:i])
	}
	return ""
}

// resolvePricingLocked 按「自定义 → 精确 → 同名候选 → 去中性后缀后估算」的顺序解析模型价格。
// 不再做子串模糊匹配：foo1-model 这类名字不会被配到 o1 上。调用方必须持有 s.mu 的写锁。
func (s *Service) resolvePricingLocked(model string) pricingLookup {
	if entry, ok := s.custom[customKey(model)]; ok {
		return pricingLookup{entry: entry, kind: MatchCustom, key: entry.customModel}
	}
	if lookup, ok := s.exactLocked(model); ok {
		return lookup
	}
	if lookup, ok := s.tailLocked(model); ok {
		return lookup
	}

	base := baseModelName(model)
	stem := stripNeutralSuffix(lastSegment(base))
	if stem == "" {
		return pricingLookup{kind: MatchNone}
	}
	if normalizeName(stem) != normalizeName(lastSegment(base)) {
		if lookup, ok := s.exactLocked(stem); ok {
			lookup.kind = MatchEstimated
			return lookup
		}
		if lookup, ok := s.tailLocked(stem); ok {
			lookup.kind = MatchEstimated
			return lookup
		}
	}
	if candidates := s.byStem[normalizeName(stem)]; len(candidates) > 0 {
		key := candidates[0]
		return pricingLookup{entry: s.pricingMap[key], kind: MatchEstimated, key: key}
	}
	return pricingLookup{kind: MatchNone}
}

// exactLocked：原名、去区域前缀、再去 anthropic. 前缀，最后比较去掉 [..] 标记后的规范化名。
func (s *Service) exactLocked(model string) (pricingLookup, bool) {
	withoutRegion := stripRegionPrefix(model)
	withoutProvider := strings.TrimPrefix(withoutRegion, "anthropic.")
	for _, name := range []string{model, withoutRegion, withoutProvider} {
		if entry, ok := s.pricingMap[name]; ok {
			return pricingLookup{entry: entry, kind: MatchExact, key: name}, true
		}
	}
	for _, name := range []string{model, withoutProvider} {
		if key, ok := s.normalized[normalizeName(stripMarker(name))]; ok {
			return pricingLookup{entry: s.pricingMap[key], kind: MatchExact, key: key}, true
		}
	}
	return pricingLookup{}, false
}

// tailLocked 按最后一段名称找带 provider 前缀的条目（如 glm-5.1 → zai/glm-5.1）。
// 原厂条目算精确命中；只有第三方转售价时算估算。
func (s *Service) tailLocked(model string) (pricingLookup, bool) {
	candidates := s.byTail[normalizeName(lastSegment(baseModelName(model)))]
	if len(candidates) == 0 {
		return pricingLookup{}, false
	}
	key := candidates[0]
	kind := MatchEstimated
	if s.rankLocked(key) == 0 {
		kind = MatchExact
	}
	return pricingLookup{entry: s.pricingMap[key], kind: kind, key: key}, true
}

// baseModelName 去掉区域前缀、anthropic. 前缀与末尾的 [..] 标记。
func baseModelName(model string) string {
	return stripMarker(strings.TrimPrefix(stripRegionPrefix(model), "anthropic."))
}

func stripMarker(name string) string {
	return strings.TrimSpace(trailingMarker.ReplaceAllString(strings.TrimSpace(name), ""))
}

func lastSegment(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

// stripNeutralSuffix 去掉不影响价格的尾部标记：日期（20250929、2025-09-29、0528）、
// Bedrock 的 -v1:0、latest / preview / exp。highspeed、fast、turbo、thinking 等会改变价格，
// 不在此列。返回空串表示剥完后没有剩余。
func stripNeutralSuffix(name string) string {
	s := bedrockVersionSuffix.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "")
	tokens := strings.FieldsFunc(s, tokenSeparators)
	for len(tokens) > 1 {
		n := len(tokens)
		last := tokens[n-1]
		switch {
		case last == "latest" || last == "preview" || last == "exp" || last == "experimental":
			tokens = tokens[:n-1]
		case isCompactDate(last):
			tokens = tokens[:n-1]
		case n >= 4 && isYear(tokens[n-3]) && isMonth(tokens[n-2]) && isDay(last):
			tokens = tokens[:n-3]
		case n >= 3 && isMonth(tokens[n-2]) && isDay(last) && isReleaseWord(tokens[n-3]):
			// gemini-2.5-pro-preview-05-06：先去掉月日，下一轮再去掉 preview。
			tokens = tokens[:n-2]
		case n >= 3 && isMonthDay(last):
			tokens = tokens[:n-1]
		default:
			return strings.Join(tokens, "-")
		}
	}
	return strings.Join(tokens, "-")
}

func isReleaseWord(token string) bool {
	return token == "preview" || token == "exp" || token == "experimental"
}

func isDigits(token string, n int) bool {
	if len(token) != n {
		return false
	}
	for _, r := range token {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isCompactDate(token string) bool {
	return isDigits(token, 8) && strings.HasPrefix(token, "20") && isMonth(token[4:6]) && isDay(token[6:8])
}

func isYear(token string) bool { return isDigits(token, 4) && strings.HasPrefix(token, "20") }

func isMonth(token string) bool {
	return isDigits(token, 2) && token >= "01" && token <= "12"
}

func isDay(token string) bool {
	return isDigits(token, 2) && token >= "01" && token <= "31"
}

// isMonthDay 识别 deepseek-r1-0528 这类四位月日发布标记。
func isMonthDay(token string) bool {
	return isDigits(token, 4) && isMonth(token[:2]) && isDay(token[2:])
}
