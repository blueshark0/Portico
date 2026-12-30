package relay

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	routingdomain "portico/internal/routing/domain"
)

func applyRequestBodyReplacements(
	bodyBytes []byte,
	replacements []routingdomain.RequestBodyReplacement,
) ([]byte, error) {
	current := bodyBytes
	for _, replacement := range replacements {
		path := strings.TrimSpace(replacement.Path)
		if path == "" {
			continue
		}
		target := gjson.GetBytes(current, path)
		if !target.Exists() {
			continue
		}
		rawValue := []byte(strings.TrimSpace(replacement.Value))
		if !json.Valid(rawValue) {
			return bodyBytes, fmt.Errorf("请求体替换值不是合法 JSON: path=%s", path)
		}
		if matchValue := strings.TrimSpace(replacement.MatchValue); matchValue != "" {
			if !json.Valid([]byte(matchValue)) {
				return bodyBytes, fmt.Errorf("请求体匹配值不是合法 JSON: path=%s", path)
			}
			if !jsonLiteralEqual(target.Raw, matchValue) {
				continue
			}
		}
		modified, err := sjson.SetRawBytes(current, path, rawValue)
		if err != nil {
			return bodyBytes, fmt.Errorf("替换请求体字段失败: path=%s: %w", path, err)
		}
		current = modified
	}
	return current, nil
}

// 按 JSON 值匹配，忽略小数末尾的零和对象字段间的空白。
func jsonLiteralEqual(raw, literal string) bool {
	var parsedRaw, parsedLiteral interface{}
	rawErr := json.Unmarshal([]byte(raw), &parsedRaw)
	literalErr := json.Unmarshal([]byte(literal), &parsedLiteral)
	if rawErr != nil || literalErr != nil {
		return raw == literal
	}
	return reflect.DeepEqual(parsedRaw, parsedLiteral)
}
