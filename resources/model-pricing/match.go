package modelpricing

import (
	"regexp"
	"sort"
	"strings"
)

type MatchKind string

const (
	// MatchNone 没有找到价格，不计入金额。
	MatchNone MatchKind = "none"
	// MatchExact 精确命中价格表（含大小写/分隔符差异、区域前缀与第一方 provider 前缀）。
	MatchExact MatchKind = "exact"
	// MatchEstimated 适用于去除中性后缀的匹配、同名转售价和未命中时的长上下文估价。
	MatchEstimated MatchKind = "estimated"
	// MatchCustom 保留用户设置的模型名作为计价来源。
	MatchCustom MatchKind = "custom"
)

// 根据 LiteLLM 的供应商标识判断原厂。同名候选优先使用原厂报价。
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

type pricingLookup struct {
	entry *PricingEntry
	kind  MatchKind
	key   string
}

// 除构造阶段外，重建索引和清空查找缓存时须持有写锁。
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

// 同一优先级下先选前缀层级少的条目，最后按键名排序，保证结果稳定。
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

// 调用方须持有写锁。计价不做子串匹配，以免将 foo1-model 误配到 o1。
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

// 按名称末段匹配时，原厂或缺少供应商信息的无前缀条目算精确命中，转售报价算估算。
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

// 估算时可移除日期、Bedrock 版本号和预览等发布标记。
// highspeed、fast、turbo、thinking 等后缀可能影响价格，必须保留。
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
