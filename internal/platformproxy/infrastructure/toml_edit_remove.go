package infrastructure

import (
	"fmt"

	"github.com/pelletier/go-toml/v2/unstable"
)

// removeTOMLSubtree removes every source construct that defines path or
// anything below it: table headers, the key/values under them, dotted keys
// that reach into the subtree from a parent table, and inline-table members.
// Nothing else is touched, so comments, ordering and the spelling of unrelated
// values survive byte for byte. A document in which path does not exist is
// returned unchanged, and the input is never modified.
//
// Constructs go one at a time, from the end of the document towards the
// start. A table's key/values are therefore removed before its header, which
// keeps every intermediate document valid, and removing what
// applyTOMLFieldEdit appended restores the previous bytes exactly, including
// a missing final newline.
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
		// lookup only descends through tables. A path that runs through a
		// scalar or an array is absent, and no source line is mistaken for it.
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
		// Every removal deletes at least one byte, which bounds the loop.
		if len(candidate) >= len(current) {
			return nil, fmt.Errorf("toml remove %s: edit made no progress", formatTOMLPath(path))
		}
		current = candidate
	}
}

// lastSubtreeSource finds the construct of the subtree at path that starts
// latest in the document and returns the edit that removes it.
func (doc *tomlEditDocument) lastSubtreeSource(path []string) (func() []byte, bool) {
	latest := -1
	var remove func() []byte
	consider := func(start int, edit func() []byte) {
		if start > latest {
			latest, remove = start, edit
		}
	}

	// Line-oriented expressions. A key/value is resolved against the header it
	// follows rather than through doc.bindings, which leaves out the contents
	// of array tables.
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

	// Members of an inline table that itself sits above the subtree, such as
	// portico in `mcp_servers = { portico = { ... }, other = { ... } }`.
	// Members of an inline table inside the subtree go with their line.
	for _, kv := range doc.bindings {
		if kv.scope.kind != unstable.InlineTable || !tomlPathHasPrefix(kv.path, path) || tomlPathHasPrefix(kv.scope.path, path) {
			continue
		}
		consider(kv.source.start, func() []byte { return doc.deleteInlineKeyValue(kv) })
	}
	return remove, remove != nil
}
