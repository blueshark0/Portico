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

// ParseTable 解析下载的 LiteLLM 价格表。
func ParseTable(data []byte) (Table, error) {
	entries, err := parseTable(data, true)
	if err != nil {
		return Table{}, err
	}
	return Table{entries: entries}, nil
}

// Len 返回可用条目数。
func (t Table) Len() int { return len(t.entries) }

// ReplaceDownloaded 换上新下载的价格表（空表表示停用下载层），并清空查找缓存。
// 优先级仍是 内置 < 下载 < 覆盖文件 < 自定义；只影响之后的计价。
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

// BuiltinFingerprint 返回内置价格表的 SHA-256。下载表记下下载时的内置表指纹，
// 应用升级换了内置表后指纹不同，旧的下载表即视为过期。
func BuiltinFingerprint() string {
	builtinFingerprintOnce.Do(func() {
		sum := sha256.Sum256(pricingFile)
		builtinFingerprint = hex.EncodeToString(sum[:])
	})
	return builtinFingerprint
}
