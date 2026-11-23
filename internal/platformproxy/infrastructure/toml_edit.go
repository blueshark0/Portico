package infrastructure

import (
	"fmt"
	"reflect"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

type tomlFieldSpec struct {
	Key  string
	Path []string
}

type tomlFieldValue struct {
	Present bool
	Raw     string
}

type tomlEditRange struct {
	start int
	end   int
}

type tomlEditKey struct {
	text   string
	source tomlEditRange
}

type tomlEditValue struct {
	kind     unstable.Kind
	source   tomlEditRange
	children []*tomlEditKeyValue
}

type tomlEditKeyValue struct {
	keys   []tomlEditKey
	value  *tomlEditValue
	source tomlEditRange
	path   []string
	scope  *tomlEditScope
}

type tomlEditExpression struct {
	kind   unstable.Kind
	keys   []tomlEditKey
	kv     *tomlEditKeyValue
	source tomlEditRange
}

type tomlEditScope struct {
	kind     unstable.Kind
	path     []string
	expr     *tomlEditExpression
	value    *tomlEditValue
	bindings []*tomlEditKeyValue
}

type tomlEditDocument struct {
	data      []byte
	semantic  map[string]any
	root      *tomlEditScope
	exprs     []*tomlEditExpression
	scopes    []*tomlEditScope
	bindings  []*tomlEditKeyValue
	arrayPath [][]string
}

// readTOMLFieldValues locates managed scalar values without normalizing their
// spelling. In particular, strings retain their quotes in Raw.
func readTOMLFieldValues(data []byte, specs []tomlFieldSpec) (map[string]tomlFieldValue, error) {
	doc, err := parseTOMLEditDocument(data)
	if err != nil {
		return nil, err
	}

	result := make(map[string]tomlFieldValue, len(specs))
	seenKeys := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if len(spec.Path) == 0 {
			return nil, fmt.Errorf("toml field %q: empty path", spec.Key)
		}
		if _, exists := seenKeys[spec.Key]; exists {
			return nil, fmt.Errorf("toml field %q: duplicate result key", spec.Key)
		}
		seenKeys[spec.Key] = struct{}{}

		if err := doc.checkParentContainers(spec.Path); err != nil {
			return nil, err
		}
		value, found := doc.lookup(spec.Path)
		matches := doc.bindingsAt(spec.Path)
		if len(matches) > 1 {
			return nil, fmt.Errorf("toml field %s: duplicate target", formatTOMLPath(spec.Path))
		}
		if !found {
			if len(matches) != 0 {
				return nil, fmt.Errorf("toml field %s: cannot safely locate value", formatTOMLPath(spec.Path))
			}
			result[spec.Key] = tomlFieldValue{}
			continue
		}
		if isTOMLContainerValue(value) {
			return nil, fmt.Errorf("toml field %s: target is not a scalar", formatTOMLPath(spec.Path))
		}
		if len(matches) != 1 || !isTOMLScalarKind(matches[0].value.kind) {
			return nil, fmt.Errorf("toml field %s: cannot safely locate scalar", formatTOMLPath(spec.Path))
		}
		raw := matches[0].value.source
		result[spec.Key] = tomlFieldValue{Present: true, Raw: string(data[raw.start:raw.end])}
	}
	return result, nil
}

// applyTOMLFieldEdit applies one minimal source patch. The input is never
// modified, including when validation of the candidate document fails.
func applyTOMLFieldEdit(data []byte, path []string, raw string, present bool) ([]byte, error) {
	if len(path) == 0 {
		return nil, fmt.Errorf("toml edit: empty path")
	}
	doc, err := parseTOMLEditDocument(data)
	if err != nil {
		return nil, err
	}
	if err := doc.checkParentContainers(path); err != nil {
		return nil, err
	}

	if !present {
		candidate, changed, err := doc.deleteField(path)
		if err != nil {
			return nil, err
		}
		if !changed {
			return data, nil
		}
		return validateTOMLEditCandidate(candidate)
	}

	newValue, err := parseTOMLEditLiteral(raw)
	if err != nil {
		return nil, fmt.Errorf("toml edit %s: invalid literal: %w", formatTOMLPath(path), err)
	}

	oldValue, found := doc.lookup(path)
	matches := doc.bindingsAt(path)
	if len(matches) > 1 {
		return nil, fmt.Errorf("toml edit %s: duplicate target", formatTOMLPath(path))
	}
	if found {
		if isTOMLContainerValue(oldValue) {
			return nil, fmt.Errorf("toml edit %s: target is a container", formatTOMLPath(path))
		}
		if len(matches) != 1 || !isTOMLScalarKind(matches[0].value.kind) {
			return nil, fmt.Errorf("toml edit %s: cannot safely locate scalar", formatTOMLPath(path))
		}
		source := matches[0].value.source
		oldRaw := string(data[source.start:source.end])
		if oldRaw == raw || reflect.DeepEqual(oldValue, newValue) {
			return data, nil
		}
		candidate := patchTOMLBytes(data, source.start, source.end, []byte(raw))
		return validateTOMLEditCandidate(candidate)
	}
	if len(matches) != 0 {
		return nil, fmt.Errorf("toml edit %s: cannot safely locate insertion", formatTOMLPath(path))
	}

	candidate, err := doc.insertField(path, raw)
	if err != nil {
		return nil, err
	}
	return validateTOMLEditCandidate(candidate)
}

// pruneTOMLContainers removes only explicitly represented, semantically empty
// standard tables or inline-table assignments. Implicit tables have no source
// of their own to remove. Paths are applied in order, so child paths should be
// supplied before their parents.
func pruneTOMLContainers(data []byte, paths [][]string) ([]byte, error) {
	current := data
	changedAny := false
	for _, path := range paths {
		if len(path) == 0 {
			return nil, fmt.Errorf("toml prune: empty path")
		}
		doc, err := parseTOMLEditDocument(current)
		if err != nil {
			return nil, err
		}
		if err := doc.checkParentContainers(path); err != nil {
			return nil, err
		}
		value, found := doc.lookup(path)
		if !found || !isTOMLMap(value) || len(value.(map[string]any)) != 0 {
			continue
		}

		scopes := doc.scopesAt(path)
		if len(scopes) > 1 {
			return nil, fmt.Errorf("toml prune %s: duplicate container", formatTOMLPath(path))
		}
		if len(scopes) == 0 {
			continue
		}
		scope := scopes[0]
		var candidate []byte
		switch scope.kind {
		case unstable.Table:
			candidate = deleteTOMLLine(current, scope.expr.source)
		case unstable.InlineTable:
			matches := doc.bindingsAt(path)
			if len(matches) != 1 || matches[0].value != scope.value {
				return nil, fmt.Errorf("toml prune %s: cannot safely locate inline assignment", formatTOMLPath(path))
			}
			candidate = doc.deleteKeyValue(matches[0])
		default:
			continue
		}
		validated, err := validateTOMLEditCandidate(candidate)
		if err != nil {
			return nil, err
		}
		current = validated
		changedAny = true
	}
	if !changedAny {
		if _, err := parseTOMLEditDocument(data); err != nil {
			return nil, err
		}
		return data, nil
	}
	return current, nil
}

func parseTOMLEditLiteral(raw string) (any, error) {
	const prefix = "value = "
	data := []byte(prefix + raw)
	doc, err := parseTOMLEditDocument(data)
	if err != nil {
		return nil, err
	}
	if len(doc.exprs) != 1 || len(doc.root.bindings) != 1 {
		return nil, fmt.Errorf("expected exactly one value literal")
	}
	binding := doc.root.bindings[0]
	if len(binding.keys) != 1 || binding.keys[0].text != "value" || binding.value.source.start != len(prefix) || binding.value.source.end != len(data) {
		return nil, fmt.Errorf("expected one literal without surrounding input")
	}
	value, found := doc.lookup([]string{"value"})
	if !found {
		return nil, fmt.Errorf("literal did not decode")
	}
	return value, nil
}

func validateTOMLEditCandidate(candidate []byte) ([]byte, error) {
	var semantic map[string]any
	if err := toml.Unmarshal(candidate, &semantic); err != nil {
		return nil, fmt.Errorf("invalid TOML edit candidate: %w", err)
	}
	// The unstable parser catches any discrepancy between the two frontends
	// before the candidate is allowed to escape this module.
	if _, err := parseTOMLEditDocument(candidate); err != nil {
		return nil, fmt.Errorf("invalid TOML edit candidate: %w", err)
	}
	return candidate, nil
}
