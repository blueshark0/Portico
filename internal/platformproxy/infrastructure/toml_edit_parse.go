package infrastructure

import (
	"bytes"
	"fmt"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

func parseTOMLEditDocument(data []byte) (*tomlEditDocument, error) {
	semantic := make(map[string]any)
	if err := toml.Unmarshal(data, &semantic); err != nil {
		return nil, fmt.Errorf("invalid TOML: %w", err)
	}

	doc := &tomlEditDocument{data: data, semantic: semantic}
	doc.root = &tomlEditScope{kind: unstable.Invalid}
	doc.scopes = append(doc.scopes, doc.root)
	current := doc.root

	parser := unstable.Parser{}
	parser.Reset(data)
	for parser.NextExpression() {
		node := parser.Expression()
		expr := &tomlEditExpression{kind: node.Kind}
		switch node.Kind {
		case unstable.Table, unstable.ArrayTable:
			keys, err := copyTOMLEditKeys(&parser, node.Key())
			if err != nil {
				return nil, err
			}
			expr.keys = keys
			end, err := tomlTableHeaderEnd(data, keys, node.Kind)
			if err != nil {
				return nil, err
			}
			expr.source = tomlEditRange{start: keys[0].source.start, end: end}
			doc.exprs = append(doc.exprs, expr)
			path := tomlEditKeyTexts(keys)
			if node.Kind == unstable.ArrayTable {
				doc.arrayPath = append(doc.arrayPath, append([]string(nil), path...))
				current = nil
				continue
			}
			if tomlPathInsideArray(doc.arrayPath, path) {
				current = nil
				continue
			}
			scope := &tomlEditScope{kind: unstable.Table, path: path, expr: expr}
			doc.scopes = append(doc.scopes, scope)
			current = scope
		case unstable.KeyValue:
			kv, err := copyTOMLEditKeyValue(&parser, node)
			if err != nil {
				return nil, err
			}
			expr.kv = kv
			expr.source = kv.source
			doc.exprs = append(doc.exprs, expr)
			if current != nil {
				doc.indexKeyValue(current, kv)
			}
		default:
			return nil, fmt.Errorf("invalid TOML: unsupported expression kind %s", node.Kind)
		}
	}
	if err := parser.Error(); err != nil {
		return nil, fmt.Errorf("invalid TOML: %w", err)
	}
	return doc, nil
}

func copyTOMLEditKeys(parser *unstable.Parser, iterator unstable.Iterator) ([]tomlEditKey, error) {
	var keys []tomlEditKey
	for iterator.Next() {
		node := iterator.Node()
		if node.Kind != unstable.Key {
			return nil, fmt.Errorf("invalid TOML: expected key node")
		}
		source, err := tomlEditRangeFromParser(parser, node.Raw)
		if err != nil {
			return nil, err
		}
		keys = append(keys, tomlEditKey{text: string(node.Data), source: source})
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("invalid TOML: empty key")
	}
	return keys, nil
}

func copyTOMLEditKeyValue(parser *unstable.Parser, node *unstable.Node) (*tomlEditKeyValue, error) {
	keys, err := copyTOMLEditKeys(parser, node.Key())
	if err != nil {
		return nil, err
	}
	valueStart, err := tomlValueStart(parser.Data(), keys[len(keys)-1].source.end)
	if err != nil {
		return nil, err
	}
	value, err := copyTOMLEditValue(parser, node.Value(), valueStart)
	if err != nil {
		return nil, err
	}
	return &tomlEditKeyValue{
		keys:   keys,
		value:  value,
		source: tomlEditRange{start: keys[0].source.start, end: value.source.end},
	}, nil
}

func copyTOMLEditValue(parser *unstable.Parser, node *unstable.Node, valueStart int) (*tomlEditValue, error) {
	value := &tomlEditValue{kind: node.Kind}
	data := parser.Data()
	if node.Kind == unstable.InlineTable || node.Kind == unstable.Array {
		end, err := scanTOMLCompoundEnd(data, valueStart)
		if err != nil {
			return nil, err
		}
		value.source = tomlEditRange{start: valueStart, end: end}
	} else {
		raw := node.Raw
		if node.Kind != unstable.String && raw.Length == 0 {
			// Bool and date/time nodes do not consistently populate Raw. Data is
			// a subslice of Parser.Data for these scalar kinds.
			raw = parser.Range(node.Data)
		}
		source, err := tomlEditRangeFromParser(parser, raw)
		if err != nil {
			return nil, err
		}
		if source.start != valueStart {
			return nil, fmt.Errorf("invalid TOML: inconsistent value location")
		}
		value.source = source
	}

	if node.Kind == unstable.InlineTable {
		children := node.Children()
		for children.Next() {
			child := children.Node()
			if child.Kind != unstable.KeyValue {
				return nil, fmt.Errorf("invalid TOML: non-key inline child")
			}
			kv, err := copyTOMLEditKeyValue(parser, child)
			if err != nil {
				return nil, err
			}
			value.children = append(value.children, kv)
		}
	}
	return value, nil
}

func tomlEditRangeFromParser(parser *unstable.Parser, raw unstable.Range) (tomlEditRange, error) {
	start := int(raw.Offset)
	end := start + int(raw.Length)
	if start < 0 || end < start || end > len(parser.Data()) {
		return tomlEditRange{}, fmt.Errorf("invalid TOML: source range out of bounds")
	}
	return tomlEditRange{start: start, end: end}, nil
}

func tomlValueStart(data []byte, offset int) (int, error) {
	i := offset
	for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
		i++
	}
	if i >= len(data) || data[i] != '=' {
		return 0, fmt.Errorf("invalid TOML: expected equals sign")
	}
	i++
	for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
		i++
	}
	if i >= len(data) {
		return 0, fmt.Errorf("invalid TOML: missing value")
	}
	return i, nil
}

func tomlTableHeaderEnd(data []byte, keys []tomlEditKey, kind unstable.Kind) (int, error) {
	i := keys[len(keys)-1].source.end
	for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
		i++
	}
	closing := 1
	if kind == unstable.ArrayTable {
		closing = 2
	}
	if i+closing > len(data) || !bytes.Equal(data[i:i+closing], bytes.Repeat([]byte{']'}, closing)) {
		return 0, fmt.Errorf("invalid TOML: unterminated table header")
	}
	return i + closing, nil
}

// scanTOMLCompoundEnd finds a compound value's closing delimiter. The parser
// exposes the opening brace for inline tables but not their full Range.
func scanTOMLCompoundEnd(data []byte, start int) (int, error) {
	if start >= len(data) || (data[start] != '{' && data[start] != '[') {
		return 0, fmt.Errorf("invalid TOML: invalid compound value start")
	}
	stack := make([]byte, 0, 4)
	for i := start; i < len(data); {
		switch data[i] {
		case '\'', '"':
			end, err := scanTOMLStringEnd(data, i)
			if err != nil {
				return 0, err
			}
			i = end
		case '#':
			for i < len(data) && data[i] != '\n' {
				i++
			}
		case '{':
			stack = append(stack, '}')
			i++
		case '[':
			stack = append(stack, ']')
			i++
		case '}', ']':
			if len(stack) == 0 || data[i] != stack[len(stack)-1] {
				return 0, fmt.Errorf("invalid TOML: mismatched compound delimiter")
			}
			stack = stack[:len(stack)-1]
			i++
			if len(stack) == 0 {
				return i, nil
			}
		default:
			i++
		}
	}
	return 0, fmt.Errorf("invalid TOML: unterminated compound value")
}

func scanTOMLStringEnd(data []byte, start int) (int, error) {
	quote := data[start]
	triple := start+2 < len(data) && data[start+1] == quote && data[start+2] == quote
	if triple {
		for i := start + 3; i < len(data); {
			if data[i] == '\\' && quote == '"' {
				i += 2
				continue
			}
			if data[i] != quote {
				i++
				continue
			}
			j := i
			for j < len(data) && data[j] == quote {
				j++
			}
			if j-i >= 3 {
				return j, nil
			}
			i = j
		}
		return 0, fmt.Errorf("invalid TOML: unterminated multiline string")
	}
	for i := start + 1; i < len(data); i++ {
		if data[i] == '\\' && quote == '"' {
			i++
			continue
		}
		if data[i] == quote {
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("invalid TOML: unterminated string")
}

func (doc *tomlEditDocument) indexKeyValue(scope *tomlEditScope, kv *tomlEditKeyValue) {
	kv.scope = scope
	kv.path = appendTOMLPath(scope.path, tomlEditKeyTexts(kv.keys)...)
	scope.bindings = append(scope.bindings, kv)
	doc.bindings = append(doc.bindings, kv)
	if kv.value.kind != unstable.InlineTable {
		return
	}
	childScope := &tomlEditScope{kind: unstable.InlineTable, path: append([]string(nil), kv.path...), value: kv.value}
	doc.scopes = append(doc.scopes, childScope)
	for _, child := range kv.value.children {
		doc.indexKeyValue(childScope, child)
	}
}
