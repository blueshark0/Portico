package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// MaxPublicToolNameLen 按 Anthropic API 的工具名上限设置，不含 CLI 额外添加的前缀。
const MaxPublicToolNameLen = 64

const (
	truncatedBodyLen = 55
	hashSuffixLen    = 8
)

// SanitizeToolSegment 将上游工具名转换为合法的 ASCII 片段，重复转换结果不变。
func SanitizeToolSegment(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}

// PublicToolName 拼接已校验的服务名和清理后的工具名，两者都是 ASCII，可按字节截断。
// 哈希后缀用于区分截断后前缀相同的长名称。
func PublicToolName(serverName, upstreamTool string) string {
	full := serverName + "__" + SanitizeToolSegment(upstreamTool)
	if len(full) <= MaxPublicToolNameLen {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	return full[:truncatedBodyLen] + "_" + hex.EncodeToString(sum[:])[:hashSuffixLen]
}
