package infrastructure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const claudeMcpEntryJSON = `{"type":"http","url":"http://127.0.0.1:18100/mcp","headers":{"Authorization":"Bearer portico"}}`

func writeClaudeConfig(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(claudeConfigPath(t), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertClaudeConfig(t *testing.T, want string) {
	t.Helper()
	content, err := os.ReadFile(claudeConfigPath(t))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(content) != want {
		t.Fatalf(".claude.json 内容不符:\n got: %q\nwant: %q", content, want)
	}
}

func assertClaudeMcpEntry(t *testing.T) {
	t.Helper()
	servers, _ := readClaudeConfig(t)["mcpServers"].(map[string]any)
	entry, _ := servers["portico"].(map[string]any)
	headers, _ := entry["headers"].(map[string]any)
	if len(entry) != 3 || entry["type"] != "http" || entry["url"] != "http://127.0.0.1:18100/mcp" ||
		len(headers) != 1 || headers["Authorization"] != "Bearer portico" {
		t.Fatalf("网关条目与期望不一致: %#v", entry)
	}
}

// 只读目录能阻止普通用户创建原子写入所需的临时文件。
func freezeClaudeHome(t *testing.T) {
	t.Helper()
	home := filepath.Dir(claudeConfigPath(t))
	if err := os.Chmod(home, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o755) })
}

// 旧版重编码整份文件时会重排键、转义 HTML 字符、改写小数格式，还会损失大整数精度。
func TestClaudeInjectAndRemoveKeepRestOfFileByteExact(t *testing.T) {
	m := newClaudeManager(t)
	seed := "{\n" +
		"  \"numStartups\": 42,\n" +
		"  \"installMethod\": \"native\",\n" +
		"  \"bigId\": 12345678901234567890,\n" +
		"  \"ratio\": 1.0,\n" +
		"  \"tipsHistory\": {\n" +
		"    \"shift-enter\": 3\n" +
		"  },\n" +
		"  \"lastTip\": \"use <tab> & enter\",\n" +
		"  \"projects\": {\n" +
		"    \"/home/me/app\": {\n" +
		"      \"allowedTools\": [],\n" +
		"      \"history\": [\n" +
		"        {\n" +
		"          \"display\": \"\\u4f60\\u597d\"\n" +
		"        }\n" +
		"      ]\n" +
		"    }\n" +
		"  },\n" +
		"  \"userID\": \"abc\"\n" +
		"}\n"
	writeClaudeConfig(t, seed)

	if err := m.InjectMcp(); err != nil {
		t.Fatalf("InjectMcp: %v", err)
	}
	want := strings.TrimSuffix(seed, "}\n") + `,"mcpServers":{"portico":` + claudeMcpEntryJSON + "}}\n"
	assertClaudeConfig(t, want)
	assertClaudeMcpEntry(t)

	if err := m.RemoveMcp(); err != nil {
		t.Fatalf("RemoveMcp: %v", err)
	}
	assertClaudeConfig(t, seed)
}

func TestClaudeInjectRemoveRoundTripAcrossLayouts(t *testing.T) {
	seeds := map[string]string{
		"Claude Code 默认格式": "{\n  \"theme\": \"dark\"\n}\n",
		"末尾没有换行":           "{\n  \"theme\": \"dark\"\n}",
		"紧凑":               `{"theme":"dark","projects":{"/p":{"history":[]}}}`,
		"已有其他服务":           "{\n  \"mcpServers\": {\n    \"other\": {\n      \"type\": \"stdio\",\n      \"command\": \"x\"\n    }\n  },\n  \"theme\": \"dark\"\n}\n",
		"制表符缩进":            "{\n\t\"theme\": \"dark\"\n}\n",
		"CRLF 换行":          "{\r\n  \"theme\": \"dark\"\r\n}\r\n",
		"空对象":              "{}",
		"空对象带换行":           "{}\n",
		"大整数与转义":           "{\"bigId\":12345678901234567890,\"tip\":\"<a> & b\",\"greeting\":\"\\u4f60\\u597d\"}\n",
	}
	for name, seed := range seeds {
		t.Run(name, func(t *testing.T) {
			m := newClaudeManager(t)
			writeClaudeConfig(t, seed)

			if err := m.InjectMcp(); err != nil {
				t.Fatalf("InjectMcp: %v", err)
			}
			assertClaudeMcpEntry(t)
			if ok, err := m.McpStatus(); err != nil || !ok {
				t.Fatalf("注入后 McpStatus: %v, %v", ok, err)
			}

			if err := m.RemoveMcp(); err != nil {
				t.Fatalf("RemoveMcp: %v", err)
			}
			assertClaudeConfig(t, seed)
			if ok, err := m.McpStatus(); err != nil || ok {
				t.Fatalf("移除后 McpStatus: %v, %v", ok, err)
			}
		})
	}
}

// 没有快照可区分原有的空对象和注入时新建的对象，移除最后一项时统一删除父键。
func TestClaudeRemovePrunesServersKeyThatBecameEmpty(t *testing.T) {
	m := newClaudeManager(t)
	writeClaudeConfig(t, "{\n  \"mcpServers\": {},\n  \"theme\": \"dark\"\n}\n")
	if err := m.InjectMcp(); err != nil {
		t.Fatalf("InjectMcp: %v", err)
	}
	if err := m.RemoveMcp(); err != nil {
		t.Fatalf("RemoveMcp: %v", err)
	}
	assertClaudeConfig(t, "{\n  \"theme\": \"dark\"\n}\n")
}

func TestClaudeInjectReplacesStaleEntryInPlace(t *testing.T) {
	m := newClaudeManager(t)
	stale := "{\n" +
		"      \"type\": \"http\",\n" +
		"      \"url\": \"http://127.0.0.1:9999/mcp\",\n" +
		"      \"extra\": true\n" +
		"    }"
	seed := "{\n" +
		"  \"mcpServers\": {\n" +
		"    \"alpha\": {\"type\": \"stdio\", \"command\": \"a\"},\n" +
		"    \"portico\": " + stale + ",\n" +
		"    \"beta\": {\"type\": \"stdio\", \"command\": \"b\"}\n" +
		"  },\n" +
		"  \"numStartups\": 7\n" +
		"}\n"
	writeClaudeConfig(t, seed)

	if err := m.InjectMcp(); err != nil {
		t.Fatalf("InjectMcp: %v", err)
	}
	assertClaudeConfig(t, strings.Replace(seed, stale, claudeMcpEntryJSON, 1))
	assertClaudeMcpEntry(t)
}

func TestClaudeInjectIsIdempotentAcrossFormatting(t *testing.T) {
	m := newClaudeManager(t)
	seed := "{\n" +
		"  \"mcpServers\": {\n" +
		"    \"portico\": {\n" +
		"      \"headers\": {\n" +
		"        \"Authorization\": \"Bearer portico\"\n" +
		"      },\n" +
		"      \"url\": \"http://127.0.0.1:18100/mcp\",\n" +
		"      \"type\": \"http\"\n" +
		"    }\n" +
		"  }\n" +
		"}\n"
	writeClaudeConfig(t, seed)
	freezeClaudeHome(t)
	if err := m.InjectMcp(); err != nil {
		t.Fatalf("内容一致时不应写盘: %v", err)
	}
	assertClaudeConfig(t, seed)
}

func TestClaudeRemoveWithoutEntryDoesNotWrite(t *testing.T) {
	seeds := map[string]string{
		"没有 mcpServers":    "{\n  \"theme\": \"dark\"\n}\n",
		"只有别的服务":           "{\"mcpServers\":{\"other\":{\"type\":\"stdio\",\"command\":\"x\"}}}",
		"用户留的空 mcpServers": "{\n  \"mcpServers\": {},\n  \"theme\": \"dark\"\n}\n",
		"mcpServers 是数组":   "{\"mcpServers\":[{\"portico\":1}]}",
		"mcpServers 是字符串":  "{\"mcpServers\":\"portico\"}",
	}
	for name, seed := range seeds {
		t.Run(name, func(t *testing.T) {
			m := newClaudeManager(t)
			writeClaudeConfig(t, seed)
			freezeClaudeHome(t)
			if err := m.RemoveMcp(); err != nil {
				t.Fatalf("没有条目时 RemoveMcp 应为 no-op: %v", err)
			}
			assertClaudeConfig(t, seed)
			if ok, err := m.McpStatus(); err != nil || ok {
				t.Fatalf("McpStatus: %v, %v", ok, err)
			}
		})
	}
}

func TestClaudeInjectRefusesNonObjectContainers(t *testing.T) {
	seeds := map[string]string{
		"mcpServers 是数组": "{\"mcpServers\": [], \"theme\": \"dark\"}\n",
		"根节点是数组":         "[1, 2]\n",
	}
	for name, seed := range seeds {
		t.Run(name, func(t *testing.T) {
			m := newClaudeManager(t)
			writeClaudeConfig(t, seed)
			if err := m.InjectMcp(); err == nil {
				t.Fatal("应报错")
			}
			assertClaudeConfig(t, seed)
		})
	}
}

// 代理开关和 MCP 注入共用 JSON 编辑逻辑，都可能新增根级键。
func TestClaudeProxyToggleRestoresTrailingNewline(t *testing.T) {
	m := newClaudeManager(t)
	settingsPath := filepath.Join(filepath.Dir(claudeConfigPath(t)), ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := "{\n  \"theme\": \"dark\"\n}\n"
	if err := os.WriteFile(settingsPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.EnableProxy(); err != nil {
		t.Fatalf("EnableProxy: %v", err)
	}
	enabled, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(enabled) == seed || !strings.HasSuffix(string(enabled), "}\n") {
		t.Fatalf("启用后应写入 env 且保留结尾换行: %q", enabled)
	}
	if err := m.DisableProxy(); err != nil {
		t.Fatalf("DisableProxy: %v", err)
	}
	restored, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != seed {
		t.Fatalf("停用后应逐字节还原:\n got: %q\nwant: %q", restored, seed)
	}
}
