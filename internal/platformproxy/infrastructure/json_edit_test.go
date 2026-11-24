package infrastructure

import (
	"strings"
	"testing"
)

func TestJSONFieldEditsPreserveStructureAndOrder(t *testing.T) {
	input := []byte(`{
  "z": 1,
  "env": {
    "OTHER": "keep",
    "ANTHROPIC_AUTH_TOKEN": "old",
    "ANTHROPIC_BASE_URL": "http://old"
  },
  "a": {"nested": true}
}`)
	updated, err := applyJSONFieldEdits(input, []jsonFieldEdit{
		{Path: "env.ANTHROPIC_AUTH_TOKEN", Raw: `"portico"`, Present: true},
		{Path: "env.ANTHROPIC_BASE_URL", Raw: `"http://127.0.0.1:18100"`, Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	expected := strings.Replace(string(input), `"old"`, `"portico"`, 1)
	expected = strings.Replace(expected, `"http://old"`, `"http://127.0.0.1:18100"`, 1)
	if string(updated) != expected {
		t.Fatalf("除目标值外不应改变任何字节:\n--- got ---\n%s\n--- want ---\n%s", updated, expected)
	}
}

func TestJSONFieldEditsInsertAndDeleteWithoutReordering(t *testing.T) {
	input := []byte(`{"before":1,"env":{"keep":2},"after":3}`)
	updated, err := applyJSONFieldEdits(input, []jsonFieldEdit{
		{Path: "env.ANTHROPIC_AUTH_TOKEN", Raw: `"portico"`, Present: true},
		{Path: "env.ANTHROPIC_BASE_URL", Raw: `"url"`, Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	expected := `{"before":1,"env":{"keep":2,"ANTHROPIC_AUTH_TOKEN":"portico","ANTHROPIC_BASE_URL":"url"},"after":3}`
	if string(updated) != expected {
		t.Fatalf("插入不应改变已有结构: got %s want %s", updated, expected)
	}
	restored, err := applyJSONFieldEdits(updated, []jsonFieldEdit{
		{Path: "env.ANTHROPIC_AUTH_TOKEN", Present: false},
		{Path: "env.ANTHROPIC_BASE_URL", Present: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(input) {
		t.Fatalf("删除新增字段后应恢复原字节: got %s want %s", restored, input)
	}
}

func TestJSONFieldEditsSemanticEqualKeepsRawRepresentation(t *testing.T) {
	input := []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"portico"}}`)
	updated, err := applyJSONFieldEdits(input, []jsonFieldEdit{
		{Path: "env.ANTHROPIC_AUTH_TOKEN", Raw: `"portico"`, Present: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(updated) != string(input) {
		t.Fatalf("语义相同的字符串不应重写原始表示: got %s want %s", updated, input)
	}
}

func TestJSONFieldSnapshotDistinguishesNullAndMissing(t *testing.T) {
	values, err := readJSONFieldValues([]byte(`{"env":{"present":null}}`), []string{"env.present", "env.missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(values["env.present"]) != 1 || values["env.present"][0] != "null" {
		t.Fatalf("null 应作为存在的 raw 值保存: %#v", values)
	}
	if values["env.missing"] != nil {
		t.Fatalf("缺失字段应为 nil: %#v", values["env.missing"])
	}
}

func TestPruneJSONContainersOnlyRemovesEmpty(t *testing.T) {
	input := []byte(`{"before":1,"empty":{},"nonempty":{"keep":2},"after":3}`)
	updated, err := pruneJSONContainers(input, []string{"empty", "nonempty"})
	if err != nil {
		t.Fatal(err)
	}
	expected := `{"before":1,"nonempty":{"keep":2},"after":3}`
	if string(updated) != expected {
		t.Fatalf("只应删除空对象: got %s want %s", updated, expected)
	}
}

func TestJSONFieldEditsRejectInvalidParentWithoutChangingInput(t *testing.T) {
	input := []byte(`{"env":"do-not-replace","keep":1}`)
	updated, err := applyJSONFieldEdits(input, []jsonFieldEdit{{Path: "env.KEY", Raw: `"x"`, Present: true}})
	if err == nil {
		t.Fatal("父节点不是对象时应报错")
	}
	if updated != nil || string(input) != `{"env":"do-not-replace","keep":1}` {
		t.Fatalf("失败不得修改原输入: %s", updated)
	}
}

// sjson 往根对象追加新键时会丢掉根对象之后的空白。新增再删除必须能逐字节
// 还原，所以这段空白（通常是结尾换行）要原样保留。
func TestJSONFieldEditsKeepTrailingWhitespace(t *testing.T) {
	bodies := map[string]string{
		"紧凑":  `{"a":1}`,
		"格式化": "{\n  \"a\": 1\n}",
		"空对象": `{}`,
	}
	tails := map[string]string{"无": "", "LF": "\n", "CRLF": "\r\n", "多个空行": "\n\n"}
	for bodyName, body := range bodies {
		for tailName, tail := range tails {
			t.Run(bodyName+"/"+tailName, func(t *testing.T) {
				input := []byte(body + tail)
				added, err := applyJSONFieldEdits(input, []jsonFieldEdit{{Path: "env.KEY", Raw: `"x"`, Present: true}})
				if err != nil {
					t.Fatal(err)
				}
				if string(added) == string(input) || !strings.HasSuffix(string(added), "}"+tail) ||
					strings.HasSuffix(strings.TrimSuffix(string(added), tail), "\n") {
					t.Fatalf("新增根级键后结尾空白应与原文一致: %q", added)
				}
				removed, err := applyJSONFieldEdits(added, []jsonFieldEdit{{Path: "env.KEY", Present: false}})
				if err != nil {
					t.Fatal(err)
				}
				restored, err := pruneJSONContainers(removed, []string{"env"})
				if err != nil {
					t.Fatal(err)
				}
				if string(restored) != string(input) {
					t.Fatalf("新增再删除应逐字节还原:\n got: %q\nwant: %q", restored, input)
				}
			})
		}
	}
}

func TestJSONFieldEditsWithoutChangeReturnInputUntouched(t *testing.T) {
	input := []byte("{\n  \"env\": {\"KEY\": \"x\"}\n}\n")
	updated, err := applyJSONFieldEdits(input, []jsonFieldEdit{{Path: "env.KEY", Raw: `"x"`, Present: true}})
	if err != nil {
		t.Fatal(err)
	}
	if string(updated) != string(input) {
		t.Fatalf("没有实际改动时应原样返回: %q", updated)
	}
}
