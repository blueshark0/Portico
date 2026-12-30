package modelpricing

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// Table 是解析好的 LiteLLM 价格表，已剔除没有 token 单价的条目。
type Table struct {
	entries map[string]*PricingEntry
}

func ParseTable(data []byte) (Table, error) {
	entries, err := parseTable(data, true)
	if err != nil {
		return Table{}, err
	}
	return Table{entries: entries}, nil
}

func (t Table) Len() int { return len(t.entries) }

// ReplaceDownloaded 替换下载表并清空查找缓存。传入空表即可停用下载层。
func (s *Service) ReplaceDownloaded(table Table) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.downloaded = table.entries
	s.rebuildLocked()
}

var (
	builtinFingerprintOnce sync.Once
	builtinFingerprint     string
)

// BuiltinFingerprint 用于在内置表发生变化时识别过期的下载表。
func BuiltinFingerprint() string {
	builtinFingerprintOnce.Do(func() {
		sum := sha256.Sum256(pricingFile)
		builtinFingerprint = hex.EncodeToString(sum[:])
	})
	return builtinFingerprint
}
