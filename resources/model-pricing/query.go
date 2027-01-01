package modelpricing

import (
	"sort"
	"strings"
)

// Resolve 只按模型名返回计价种类和条目，不考虑用量触发的长上下文估价。
func (s *Service) Resolve(model string) (MatchKind, string) {
	if s == nil || strings.TrimSpace(model) == "" {
		return MatchNone, ""
	}
	lookup := s.lookup(model)
	if lookup.entry == nil {
		return MatchNone, ""
	}
	return lookup.kind, lookup.key
}

type Candidate struct {
	Key      string
	Provider string
	Entry    PricingEntry
}

// Search 排除自定义价格。名称末段完全匹配的排在前缀匹配之前，同类结果按供应商优先级和键名长度排序。
func (s *Service) Search(query string, limit int) []Candidate {
	q := normalizeName(strings.TrimSpace(query))
	if s == nil || q == "" || limit <= 0 {
		return nil
	}
	type scored struct {
		key   string
		match int
		rank  int
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	hits := make([]scored, 0, 64)
	for key := range s.pricingMap {
		if !strings.Contains(normalizeName(key), q) {
			continue
		}
		tail := normalizeName(lastSegment(key))
		match := 2
		switch {
		case tail == q:
			match = 0
		case strings.HasPrefix(tail, q):
			match = 1
		}
		hits = append(hits, scored{key: key, match: match, rank: s.rankLocked(key)})
	}
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.match != b.match {
			return a.match < b.match
		}
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if len(a.key) != len(b.key) {
			return len(a.key) < len(b.key)
		}
		return a.key < b.key
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	result := make([]Candidate, 0, len(hits))
	for _, hit := range hits {
		result = append(result, Candidate{Key: hit.key, Provider: s.providerOfLocked(hit.key), Entry: *s.pricingMap[hit.key]})
	}
	return result
}

func (s *Service) Counts() (builtin, downloaded, override, custom int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := len(s.override)
	for k := range s.synced {
		if _, ok := s.override[k]; !ok {
			count++
		}
	}
	return len(s.builtin), len(s.downloaded), count, len(s.custom)
}
