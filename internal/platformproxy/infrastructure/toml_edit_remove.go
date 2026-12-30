package infrastructure

import (
	"fmt"

	"github.com/pelletier/go-toml/v2/unstable"
)

// 删除子树时保留无关内容的原始字节，始终不改动输入，路径不存在时直接返回原文。
// 倒序删除可先删键值再删表头，确保每步都能解析，撤销追加时也能还原末尾的换行状态。
func removeTOMLSubtree(data []byte, path []string) ([]byte, error) {
	if len(path) == 0 {
		return nil, fmt.Errorf("toml remove: empty path")
	}
	current := data
	for {
		doc, err := parseTOMLEditDocument(current)
		if err != nil {
			return nil, err
		}
		// 路径的父级若是标量或数组，视为路径不存在。
		if _, exists := doc.lookup(path); !exists {
			return current, nil
		}
		remove, found := doc.lastSubtreeSource(path)
		if !found {
			return nil, fmt.Errorf("toml remove %s: cannot safely locate source", formatTOMLPath(path))
		}
		candidate, err := validateTOMLEditCandidate(remove())
		if err != nil {
			return nil, err
		}
		if len(candidate) >= len(current) {
			return nil, fmt.Errorf("toml remove %s: edit made no progress", formatTOMLPath(path))
		}
		current = candidate
	}
}

func (doc *tomlEditDocument) lastSubtreeSource(path []string) (func() []byte, bool) {
	latest := -1
	var remove func() []byte
	consider := func(start int, edit func() []byte) {
		if start > latest {
			latest, remove = start, edit
		}
	}

	// 索引会跳过表数组中的键值，须结合最近的表头解析每行的完整路径。
	var header []string
	for _, expr := range doc.exprs {
		var full []string
		switch expr.kind {
		case unstable.Table, unstable.ArrayTable:
			header = tomlEditKeyTexts(expr.keys)
			full = header
		case unstable.KeyValue:
			full = appendTOMLPath(header, tomlEditKeyTexts(expr.kv.keys)...)
		default:
			continue
		}
		if tomlPathHasPrefix(full, path) {
			source := expr.source
			consider(source.start, func() []byte { return deleteTOMLLine(doc.data, source) })
		}
	}

	// 内联表跨越子树边界时只删匹配的成员。子树内部的内联表会随所在行一起删除。
	for _, kv := range doc.bindings {
		if kv.scope.kind != unstable.InlineTable || !tomlPathHasPrefix(kv.path, path) || tomlPathHasPrefix(kv.scope.path, path) {
			continue
		}
		consider(kv.source.start, func() []byte { return doc.deleteInlineKeyValue(kv) })
	}
	return remove, remove != nil
}
