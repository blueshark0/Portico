package infrastructure

import (
	"bytes"
	"fmt"

	"github.com/pelletier/go-toml/v2/unstable"
)

func (doc *tomlEditDocument) lookup(path []string) (any, bool) {
	var current any = doc.semantic
	for _, key := range path {
		container, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = container[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func (doc *tomlEditDocument) checkParentContainers(path []string) error {
	for i := 1; i < len(path); i++ {
		value, found := doc.lookup(path[:i])
		if found && !isTOMLMap(value) {
			return fmt.Errorf("toml path %s: parent %s is not a table", formatTOMLPath(path), formatTOMLPath(path[:i]))
		}
	}
	return nil
}

func (doc *tomlEditDocument) bindingsAt(path []string) []*tomlEditKeyValue {
	var matches []*tomlEditKeyValue
	for _, binding := range doc.bindings {
		if tomlPathsEqual(binding.path, path) {
			matches = append(matches, binding)
		}
	}
	return matches
}

func (doc *tomlEditDocument) scopesAt(path []string) []*tomlEditScope {
	var matches []*tomlEditScope
	for _, scope := range doc.scopes {
		if len(scope.path) == 0 && scope.kind == unstable.Invalid {
			continue
		}
		if tomlPathsEqual(scope.path, path) {
			matches = append(matches, scope)
		}
	}
	return matches
}

func (doc *tomlEditDocument) deleteField(path []string) ([]byte, bool, error) {
	value, found := doc.lookup(path)
	matches := doc.bindingsAt(path)
	if len(matches) > 1 {
		return nil, false, fmt.Errorf("toml delete %s: duplicate target", formatTOMLPath(path))
	}
	if !found {
		if len(matches) != 0 {
			return nil, false, fmt.Errorf("toml delete %s: cannot safely locate value", formatTOMLPath(path))
		}
		return doc.data, false, nil
	}
	if isTOMLContainerValue(value) {
		return nil, false, fmt.Errorf("toml delete %s: target is a container", formatTOMLPath(path))
	}
	if len(matches) != 1 || !isTOMLScalarKind(matches[0].value.kind) {
		return nil, false, fmt.Errorf("toml delete %s: cannot safely locate scalar", formatTOMLPath(path))
	}
	return doc.deleteKeyValue(matches[0]), true, nil
}

func (doc *tomlEditDocument) deleteKeyValue(kv *tomlEditKeyValue) []byte {
	if kv.scope.kind != unstable.InlineTable {
		return deleteTOMLLine(doc.data, kv.source)
	}
	return doc.deleteInlineKeyValue(kv)
}

func (doc *tomlEditDocument) deleteInlineKeyValue(kv *tomlEditKeyValue) []byte {
	children := kv.scope.value.children
	index := -1
	for i, child := range children {
		if child == kv {
			index = i
			break
		}
	}
	if index < 0 {
		return doc.data
	}
	if len(children) == 1 {
		return patchTOMLBytes(doc.data, kv.source.start, kv.source.end, nil)
	}
	if index+1 < len(children) {
		// Removing the first item together with its following separator keeps
		// the whitespace that originally preceded the old first item.
		return patchTOMLBytes(doc.data, kv.source.start, children[index+1].source.start, nil)
	}
	// For a later item, remove its preceding separator and the item itself.
	return patchTOMLBytes(doc.data, children[index-1].value.source.end, kv.source.end, nil)
}

func (doc *tomlEditDocument) insertField(path []string, raw string) ([]byte, error) {
	parent := path[:len(path)-1]
	if len(parent) == 0 {
		return doc.insertLine(doc.root, path, raw, nil, false)
	}

	if scopes := doc.scopesAt(parent); len(scopes) > 1 {
		return nil, fmt.Errorf("toml insert %s: duplicate parent container", formatTOMLPath(parent))
	} else if len(scopes) == 1 {
		return doc.insertIntoScope(scopes[0], path[len(scopes[0].path):], raw, nil, false)
	}

	if scope, exemplar, ok := doc.findDottedScope(parent); ok {
		return doc.insertIntoScope(scope, path[len(scope.path):], raw, exemplar, false)
	}

	ancestor := doc.deepestExistingAncestor(parent)
	if len(ancestor) > 0 {
		if scopes := doc.scopesAt(ancestor); len(scopes) > 1 {
			return nil, fmt.Errorf("toml insert %s: duplicate ancestor container", formatTOMLPath(ancestor))
		} else if len(scopes) == 1 {
			scope := scopes[0]
			switch scope.kind {
			case unstable.InlineTable:
				return doc.insertInline(scope, path[len(scope.path):], raw, nil, true)
			case unstable.Table:
				if exemplar := lastTOMLDottedBinding(scope); exemplar != nil {
					return doc.insertLine(scope, path[len(scope.path):], raw, exemplar, false)
				}
				if exemplar := lastTOMLInlineBinding(scope); exemplar != nil {
					return doc.insertLine(scope, path[len(scope.path):], raw, exemplar, true)
				}
			}
		}
		if scope, exemplar, ok := doc.findDottedScope(ancestor); ok {
			return doc.insertIntoScope(scope, path[len(scope.path):], raw, exemplar, false)
		}
	}

	return doc.appendStandardTable(parent, path[len(path)-1], raw)
}

func (doc *tomlEditDocument) insertIntoScope(scope *tomlEditScope, relative []string, raw string, exemplar *tomlEditKeyValue, nested bool) ([]byte, error) {
	if scope.kind == unstable.InlineTable {
		return doc.insertInline(scope, relative, raw, exemplar, nested)
	}
	return doc.insertLine(scope, relative, raw, exemplar, nested)
}

func (doc *tomlEditDocument) insertLine(scope *tomlEditScope, relative []string, raw string, exemplar *tomlEditKeyValue, nested bool) ([]byte, error) {
	if scope.kind == unstable.InlineTable || len(relative) == 0 {
		return nil, fmt.Errorf("toml insert: invalid line scope")
	}
	format := exemplar
	var anchor *tomlEditKeyValue
	if scope.kind == unstable.Table {
		if exemplar != nil {
			anchor = exemplar
		} else if len(scope.bindings) > 0 {
			anchor = scope.bindings[len(scope.bindings)-1]
		}
		if format == nil {
			format = anchor
		}
	} else {
		if exemplar != nil {
			anchor = exemplar
		} else if len(scope.bindings) > 0 {
			anchor = scope.bindings[len(scope.bindings)-1]
		}
		if format == nil {
			format = anchor
		}
	}

	separator := " = "
	indent := ""
	if format != nil {
		separator = string(doc.data[format.keys[len(format.keys)-1].source.end:format.value.source.start])
		lineStart := tomlLineStart(doc.data, format.source.start)
		indent = string(doc.data[lineStart:format.source.start])
	}
	key := formatTOMLKeyPathLike(doc.data, relative, format)
	assignment := key + separator + raw
	if nested {
		assignment = formatTOMLNestedAssignment(relative, raw, separator, doc.data, format)
	}
	line := indent + assignment

	if anchor != nil {
		return insertTOMLLineAfter(doc.data, anchor.source.end, line), nil
	}
	if scope.kind == unstable.Table {
		return insertTOMLLineAfter(doc.data, scope.expr.source.end, line), nil
	}
	return insertTOMLLineAtRootStart(doc.data, line), nil
}

func (doc *tomlEditDocument) insertInline(scope *tomlEditScope, relative []string, raw string, exemplar *tomlEditKeyValue, nested bool) ([]byte, error) {
	if scope.kind != unstable.InlineTable || len(relative) == 0 {
		return nil, fmt.Errorf("toml insert: invalid inline scope")
	}
	format := exemplar
	if format == nil && len(scope.bindings) > 0 {
		format = scope.bindings[0]
	}
	separator := " = "
	if format != nil {
		separator = string(doc.data[format.keys[len(format.keys)-1].source.end:format.value.source.start])
	}
	assignment := formatTOMLKeyPathLike(doc.data, relative, format) + separator + raw
	if nested {
		assignment = formatTOMLNestedAssignment(relative, raw, separator, doc.data, format)
	}

	open := scope.value.source.start
	position := open + 1
	if len(scope.value.children) > 0 {
		for position < len(doc.data) && (doc.data[position] == ' ' || doc.data[position] == '\t') {
			position++
		}
		assignment += doc.inlineSeparator(scope.value)
	}
	return patchTOMLBytes(doc.data, position, position, []byte(assignment)), nil
}

func (doc *tomlEditDocument) inlineSeparator(value *tomlEditValue) string {
	for i := 0; i+1 < len(value.children); i++ {
		start := value.children[i].value.source.end
		end := value.children[i+1].source.start
		if bytes.IndexByte(doc.data[start:end], ',') >= 0 {
			return string(doc.data[start:end])
		}
	}
	return ", "
}

func (doc *tomlEditDocument) findDottedScope(container []string) (*tomlEditScope, *tomlEditKeyValue, bool) {
	var bestScope *tomlEditScope
	var bestBinding *tomlEditKeyValue
	for _, scope := range doc.scopes {
		if len(scope.path) >= len(container) || !tomlPathHasPrefix(container, scope.path) {
			continue
		}
		if bestScope != nil && len(scope.path) < len(bestScope.path) {
			continue
		}
		relative := container[len(scope.path):]
		for _, binding := range scope.bindings {
			keys := tomlEditKeyTexts(binding.keys)
			if len(keys) > len(relative) && tomlPathsEqual(keys[:len(relative)], relative) {
				if bestScope == nil || len(scope.path) > len(bestScope.path) {
					bestScope = scope
					bestBinding = binding
				} else if scope == bestScope {
					bestBinding = binding
				}
			}
		}
	}
	return bestScope, bestBinding, bestScope != nil
}

func (doc *tomlEditDocument) deepestExistingAncestor(parent []string) []string {
	for length := len(parent); length > 0; length-- {
		if value, found := doc.lookup(parent[:length]); found && isTOMLMap(value) {
			return append([]string(nil), parent[:length]...)
		}
	}
	return nil
}

func (doc *tomlEditDocument) appendStandardTable(parent []string, key, raw string) ([]byte, error) {
	if len(parent) == 0 {
		return nil, fmt.Errorf("toml insert: cannot append root table")
	}
	newline := detectTOMLNewline(doc.data)
	header := "[" + formatTOMLKeyPathLike(doc.data, parent, nil) + "]"
	body := formatTOMLKey(key) + " = " + raw
	block := header + newline + body
	finalNewline := len(doc.data) == 0 || hasTOMLFinalNewline(doc.data)
	if finalNewline {
		block += newline
	}
	if len(doc.data) > 0 && !hasTOMLFinalNewline(doc.data) {
		block = newline + block
	}
	return patchTOMLBytes(doc.data, len(doc.data), len(doc.data), []byte(block)), nil
}
