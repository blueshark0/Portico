package modelpricing

import (
	"sort"
	"strings"
)

// Resolve 返回新请求现在会用的计价种类与条目，不计算费用。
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

// Candidate 是价格表中的一个条目。
type Candidate struct {
	Key      string
	Provider string
	Entry    PricingEntry
}

// Search 在价格表（不含自定义价格）中按名称查找，最多返回 limit 条：
// 最后一段名称完全相同的优先，其次是以查询开头的，再按原厂优先、名称短的优先排序。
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

// Counts 返回各层的条目数：内置表、下载表、覆盖文件、自定义价格。
func (s *Service) Counts() (builtin, downloaded, override, custom int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.builtin), len(s.downloaded), len(s.override), len(s.custom)
}
