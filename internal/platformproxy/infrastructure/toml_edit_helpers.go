package infrastructure

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2/unstable"
)

func insertTOMLLineAfter(data []byte, anchorEnd int, line string) []byte {
	lineEnd := anchorEnd
	for lineEnd < len(data) && data[lineEnd] != '\n' {
		lineEnd++
	}
	if lineEnd < len(data) {
		newline := "\n"
		if lineEnd > 0 && data[lineEnd-1] == '\r' {
			newline = "\r\n"
		}
		insertAt := lineEnd + 1
		return patchTOMLBytes(data, insertAt, insertAt, []byte(line+newline))
	}
	newline := detectTOMLNewline(data)
	return patchTOMLBytes(data, len(data), len(data), []byte(newline+line))
}

func insertTOMLLineAtRootStart(data []byte, line string) []byte {
	if len(data) == 0 {
		return []byte(line + "\n")
	}
	return patchTOMLBytes(data, 0, 0, []byte(line+detectTOMLNewline(data)))
}

func deleteTOMLLine(data []byte, source tomlEditRange) []byte {
	start := tomlLineStart(data, source.start)
	end := source.end
	for end < len(data) && data[end] != '\n' {
		end++
	}
	if end < len(data) {
		return patchTOMLBytes(data, start, end+1, nil)
	}
	if start > 0 {
		start--
		if start > 0 && data[start-1] == '\r' {
			start--
		}
	}
	return patchTOMLBytes(data, start, end, nil)
}

func tomlLineStart(data []byte, offset int) int {
	if index := bytes.LastIndexByte(data[:offset], '\n'); index >= 0 {
		return index + 1
	}
	return 0
}

func detectTOMLNewline(data []byte) string {
	if index := bytes.IndexByte(data, '\n'); index > 0 && data[index-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

func hasTOMLFinalNewline(data []byte) bool {
	return len(data) > 0 && data[len(data)-1] == '\n'
}

func patchTOMLBytes(data []byte, start, end int, replacement []byte) []byte {
	result := make([]byte, 0, len(data)-(end-start)+len(replacement))
	result = append(result, data[:start]...)
	result = append(result, replacement...)
	result = append(result, data[end:]...)
	return result
}

func formatTOMLNestedAssignment(path []string, raw, separator string, data []byte, exemplar *tomlEditKeyValue) string {
	if len(path) == 1 {
		return formatTOMLKeyPathLike(data, path, exemplar) + separator + raw
	}
	key := formatTOMLKey(path[0])
	if exemplar != nil && len(exemplar.keys) > 0 && exemplar.keys[0].text == path[0] {
		key = string(data[exemplar.keys[0].source.start:exemplar.keys[0].source.end])
	}
	return key + separator + "{ " + formatTOMLNestedAssignment(path[1:], raw, separator, nil, nil) + " }"
}

func formatTOMLKeyPathLike(data []byte, path []string, exemplar *tomlEditKeyValue) string {
	var builder strings.Builder
	for i, part := range path {
		if i > 0 {
			separator := "."
			if exemplar != nil && i < len(exemplar.keys) {
				separator = string(data[exemplar.keys[i-1].source.end:exemplar.keys[i].source.start])
			}
			builder.WriteString(separator)
		}
		key := ""
		if exemplar != nil && i < len(exemplar.keys) && exemplar.keys[i].text == part {
			key = string(data[exemplar.keys[i].source.start:exemplar.keys[i].source.end])
		}
		if key == "" {
			key = formatTOMLKey(part)
		}
		builder.WriteString(key)
	}
	return builder.String()
}

func formatTOMLKey(key string) string {
	if key != "" && utf8.ValidString(key) {
		bare := true
		for i := 0; i < len(key); i++ {
			c := key[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
				bare = false
				break
			}
		}
		if bare {
			return key
		}
	}
	encoded, _ := json.Marshal(key)
	return string(encoded)
}

func formatTOMLPath(path []string) string {
	parts := make([]string, len(path))
	for i, part := range path {
		parts[i] = formatTOMLKey(part)
	}
	return strings.Join(parts, ".")
}

func tomlEditKeyTexts(keys []tomlEditKey) []string {
	result := make([]string, len(keys))
	for i, key := range keys {
		result[i] = key.text
	}
	return result
}

func appendTOMLPath(base []string, parts ...string) []string {
	result := make([]string, 0, len(base)+len(parts))
	result = append(result, base...)
	result = append(result, parts...)
	return result
}

func tomlPathsEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func tomlPathHasPrefix(path, prefix []string) bool {
	return len(prefix) <= len(path) && tomlPathsEqual(path[:len(prefix)], prefix)
}

func tomlPathInsideArray(arrayPaths [][]string, path []string) bool {
	for _, arrayPath := range arrayPaths {
		if tomlPathHasPrefix(path, arrayPath) {
			return true
		}
	}
	return false
}

func lastTOMLDottedBinding(scope *tomlEditScope) *tomlEditKeyValue {
	for i := len(scope.bindings) - 1; i >= 0; i-- {
		if len(scope.bindings[i].keys) > 1 {
			return scope.bindings[i]
		}
	}
	return nil
}

func lastTOMLInlineBinding(scope *tomlEditScope) *tomlEditKeyValue {
	for i := len(scope.bindings) - 1; i >= 0; i-- {
		if len(scope.bindings[i].keys) == 1 && scope.bindings[i].value.kind == unstable.InlineTable {
			return scope.bindings[i]
		}
	}
	return nil
}

func isTOMLScalarKind(kind unstable.Kind) bool {
	return kind != unstable.InlineTable && kind != unstable.Array
}

func isTOMLMap(value any) bool {
	_, ok := value.(map[string]any)
	return ok
}

func isTOMLContainerValue(value any) bool {
	if isTOMLMap(value) {
		return true
	}
	_, ok := value.([]map[string]any)
	if ok {
		return true
	}
	_, ok = value.([]any)
	return ok
}
