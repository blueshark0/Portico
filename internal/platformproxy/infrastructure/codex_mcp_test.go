package infrastructure

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func newCodexManager(t *testing.T) *CodexManager {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return NewCodexManager("127.0.0.1:18100")
}

func codexConfigPath(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, ".codex", "config.toml")
}

func readCodexConfig(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(codexConfigPath(t))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(content)
}

func TestCodexInjectIntoMissingFile(t *testing.T) {
	m := newCodexManager(t)
	if ok, err := m.McpStatus(); err != nil || ok {
		t.Fatalf("未注入时 McpStatus: %v, %v", ok, err)
	}
	if err := m.InjectMcp(); err != nil {
		t.Fatalf("InjectMcp: %v", err)
	}
	content := readCodexConfig(t)
	if !strings.Contains(content, "[mcp_servers.portico]") {
		t.Fatalf("缺少 mcp_servers 条目: %q", content)
	}
	if !strings.Contains(content, "http://127.0.0.1:18100/mcp") {
		t.Fatalf("缺少 url: %q", content)
	}
	if !strings.Contains(content, "Bearer portico") {
		t.Fatalf("缺少鉴权头: %q", content)
	}
	if strings.Contains(content, "\n[mcp_servers]\n") || strings.HasPrefix(content, "[mcp_servers]\n") {
		t.Fatalf("不应出现裸 [mcp_servers] 父表头: %q", content)
	}
	if ok, _ := m.McpStatus(); !ok {
		t.Fatal("注入后 McpStatus 应为 true")
	}
}

func TestCodexInjectPreservesExistingContent(t *testing.T) {
	m := newCodexManager(t)
	seed := "model = \"gpt-5\"\n\n[mcp_servers.user-own]\ncommand = \"x\"\n"
	dir := filepath.Dir(codexConfigPath(t))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexConfigPath(t), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.InjectMcp(); err != nil {
		t.Fatal(err)
	}
	// 结构性断言（go-toml 用单引号字面量输出，不做字符串样式假设）
	var raw map[string]any
	content, err := os.ReadFile(codexConfigPath(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := toml.Unmarshal(content, &raw); err != nil {
		t.Fatalf("注入后的文件应为合法 TOML: %v", err)
	}
	if raw["model"] != "gpt-5" {
		t.Fatalf("既有顶层配置丢失: %v", raw)
	}
	servers, _ := raw["mcp_servers"].(map[string]any)
	if _, ok := servers["user-own"]; !ok {
		t.Fatalf("用户既有 MCP 条目丢失: %v", servers)
	}
	entry, _ := servers["portico"].(map[string]any)
	if entry["url"] != "http://127.0.0.1:18100/mcp" {
		t.Fatalf("网关条目失真: %v", entry)
	}
}

func TestCodexInjectIdempotentSkipsWrite(t *testing.T) {
	m := newCodexManager(t)
	if err := m.InjectMcp(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(codexConfigPath(t))
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := m.InjectMcp(); err != nil {
		t.Fatalf("内容一致时不应写盘: %v", err)
	}
}

func TestCodexRemove(t *testing.T) {
	m := newCodexManager(t)
	if err := m.InjectMcp(); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveMcp(); err != nil {
		t.Fatal(err)
	}
	content := readCodexConfig(t)
	if strings.Contains(content, "mcp_servers") {
		t.Fatalf("条目移除后不应残留: %q", content)
	}
	if ok, _ := m.McpStatus(); ok {
		t.Fatal("移除后 McpStatus 应为 false")
	}
	// 幂等：再次移除、文件不存在时移除都是 no-op
	if err := m.RemoveMcp(); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(codexConfigPath(t))
	if err := m.RemoveMcp(); err != nil {
		t.Fatal(err)
	}
}

func TestCodexCorruptConfigRefusesOverwrite(t *testing.T) {
	m := newCodexManager(t)
	corrupt := []byte("[mcp_servers\nbroken")
	dir := filepath.Dir(codexConfigPath(t))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexConfigPath(t), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.InjectMcp(); err == nil {
		t.Fatal("损坏 TOML 应报错")
	}
	content, _ := os.ReadFile(codexConfigPath(t))
	if string(content) != string(corrupt) {
		t.Fatal("损坏文件不应被改写")
	}
}

// 关键路径：Enable 代理 → 手动注入 MCP → Disable 代理。
// 代理关闭只恢复自己的字段，不得回滚后来注入的 MCP 条目。
func TestCodexDisableProxyKeepsMcpEntry(t *testing.T) {
	m := newCodexManager(t)
	if err := m.EnableProxy(); err != nil {
		t.Fatal(err)
	}
	if err := m.InjectMcp(); err != nil {
		t.Fatal(err)
	}
	if err := m.DisableProxy(); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.McpStatus(); err != nil || !ok {
		t.Fatalf("Disable 代理后 MCP 条目应存续: %v, %v", ok, err)
	}
	raw, err := m.readRawConfig()
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := raw["mcp_servers"].(map[string]any)
	if !reflect.DeepEqual(servers[mcpEntryName], m.mcpEntryPayload()) {
		t.Fatalf("Disable 不得改写 MCP 条目内容: %#v", servers[mcpEntryName])
	}
	// 模型代理字段已恢复为接入前的缺失状态，MCP 条目独立保留。
	status, err := m.ProxyStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("Disable 后代理应为关闭状态")
	}
}

// 反向场景：注入 → Enable → 用户移除 → Disable。
// 字段级恢复不得重新注入用户已经移除的 MCP 条目。
func TestCodexDisableProxyRespectsMcpRemoval(t *testing.T) {
	m := newCodexManager(t)
	if err := m.InjectMcp(); err != nil {
		t.Fatal(err)
	}
	if err := m.EnableProxy(); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveMcp(); err != nil {
		t.Fatal(err)
	}
	if err := m.DisableProxy(); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.McpStatus(); err != nil || ok {
		t.Fatalf("用户移除后 Disable 不得恢复条目: %v, %v", ok, err)
	}
	// 代理也确实被禁用
	status, err := m.ProxyStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled {
		t.Fatal("Disable 后代理应为关闭状态")
	}
}

// 网关条目的标准写法：追加在文件末尾，不带多余空行，这样移除后能逐字节还原。
const codexMcpEntryText = "[mcp_servers.portico]\n" +
	"url = \"http://127.0.0.1:18100/mcp\"\n" +
	"[mcp_servers.portico.http_headers]\n" +
	"Authorization = \"Bearer portico\"\n"

func writeCodexConfig(t *testing.T, content string) {
	t.Helper()
	path := codexConfigPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertCodexConfig(t *testing.T, want string) {
	t.Helper()
	if got := readCodexConfig(t); got != want {
		t.Fatalf("config.toml 内容不符:\n got: %q\nwant: %q", got, want)
	}
}

func assertCodexMcpEntry(t *testing.T, m *CodexManager) {
	t.Helper()
	raw, err := m.readRawConfig()
	if err != nil {
		t.Fatalf("注入后的文件应为合法 TOML: %v", err)
	}
	servers, _ := raw["mcp_servers"].(map[string]any)
	if !reflect.DeepEqual(servers[mcpEntryName], m.mcpEntryPayload()) {
		t.Fatalf("网关条目与期望不一致: %#v", servers[mcpEntryName])
	}
}

// 冻结目录后任何写盘都会失败，用来证明某个操作确实没有改写文件。
func freezeCodexDir(t *testing.T) {
	t.Helper()
	dir := filepath.Dir(codexConfigPath(t))
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

// 回归：注入与移除曾把整份 config.toml 解析后重新序列化，注释、键顺序、
// 引号风格和空行全部丢失。现在条目之外的内容必须逐字节不变。
func TestCodexInjectAndRemoveKeepRestOfFileByteExact(t *testing.T) {
	m := newCodexManager(t)
	seed := "# 我的 Codex 配置\n" +
		"model = \"gpt-5\"          # 默认模型\n" +
		"approval_policy = 'on-request'\n" +
		"\n" +
		"# 自己加的 MCP\n" +
		"[mcp_servers.user-own]\n" +
		"command = \"npx\"\n" +
		"args = [\"-y\", \"some-server\"]   # 保持这个顺序\n" +
		"\n" +
		"[profiles.fast]\n" +
		"model = \"o4-mini\"\n"
	writeCodexConfig(t, seed)

	if err := m.InjectMcp(); err != nil {
		t.Fatalf("InjectMcp: %v", err)
	}
	assertCodexConfig(t, seed+codexMcpEntryText)
	assertCodexMcpEntry(t, m)

	if err := m.RemoveMcp(); err != nil {
		t.Fatalf("RemoveMcp: %v", err)
	}
	assertCodexConfig(t, seed)
}

func TestCodexInjectRemoveRoundTripAcrossLayouts(t *testing.T) {
	seeds := map[string]string{
		"空文件":              "",
		"只有注释":             "# 还没有任何配置\n",
		"末尾没有换行":           "model = \"gpt-5\"",
		"CRLF 换行":          "model = \"gpt-5\"\r\n\r\n[profiles.fast]\r\nmodel = \"o4-mini\"\r\n",
		"末尾有多个空行":          "model = \"gpt-5\"\n\n\n",
		"父表下的点分键":          "[mcp_servers]\nother.command = \"x\"   # 用户的写法\n",
		"根部内联表":            "mcp_servers = { other = { command = \"x\" } }\n",
		"已有其他服务且带尾部注释":     "[mcp_servers.other]\ncommand = \"x\"\n\n# 结尾注释\n",
		"代理字段与用户 provider": "model_provider = \"mine\"\n\n[model_providers.mine]\nname = 'Mine'\nbase_url = \"https://example.com/v1\"\n",
	}
	for name, seed := range seeds {
		t.Run(name, func(t *testing.T) {
			m := newCodexManager(t)
			writeCodexConfig(t, seed)

			if err := m.InjectMcp(); err != nil {
				t.Fatalf("InjectMcp: %v", err)
			}
			if readCodexConfig(t) == seed {
				t.Fatal("注入后文件应有变化")
			}
			assertCodexMcpEntry(t, m)
			if ok, err := m.McpStatus(); err != nil || !ok {
				t.Fatalf("注入后 McpStatus: %v, %v", ok, err)
			}

			if err := m.RemoveMcp(); err != nil {
				t.Fatalf("RemoveMcp: %v", err)
			}
			assertCodexConfig(t, seed)
			if ok, err := m.McpStatus(); err != nil || ok {
				t.Fatalf("移除后 McpStatus: %v, %v", ok, err)
			}
		})
	}
}

// 条目已存在、只是地址变了：原位改这一个值，位置、注释和其他字段的写法都不动。
func TestCodexInjectUpdatesStaleValueInPlace(t *testing.T) {
	m := newCodexManager(t)
	seed := "model = \"gpt-5\"\n" +
		"\n" +
		"[mcp_servers.portico]  # 网关\n" +
		"url = 'http://127.0.0.1:9999/mcp'   # 旧端口\n" +
		"\n" +
		"[mcp_servers.portico.http_headers]\n" +
		"Authorization = 'Bearer portico'\n" +
		"\n" +
		"[profiles.fast]\n" +
		"model = \"o4-mini\"\n"
	writeCodexConfig(t, seed)

	if err := m.InjectMcp(); err != nil {
		t.Fatalf("InjectMcp: %v", err)
	}
	want := strings.Replace(seed, "'http://127.0.0.1:9999/mcp'", "\"http://127.0.0.1:18100/mcp\"", 1)
	assertCodexConfig(t, want)
	assertCodexMcpEntry(t, m)
}

// 条目归网关所有：里面混进了别的键时整条重置，但条目之外的内容不受影响。
func TestCodexInjectResetsEntryWithForeignKeys(t *testing.T) {
	m := newCodexManager(t)
	seed := "model = \"gpt-5\" # 顶部注释保留\n" +
		"\n" +
		"[mcp_servers.portico]\n" +
		"url = \"http://127.0.0.1:18100/mcp\"\n" +
		"startup_timeout_sec = 30\n" +
		"enabled_tools = [\n" +
		"  \"a\",\n" +
		"  \"b\",\n" +
		"]\n" +
		"\n" +
		"[mcp_servers.portico.http_headers]\n" +
		"Authorization = \"Bearer portico\"\n" +
		"X-Extra = \"1\"\n" +
		"\n" +
		"[profiles.fast]\n" +
		"model = \"o4-mini\"\n"
	writeCodexConfig(t, seed)

	if err := m.InjectMcp(); err != nil {
		t.Fatalf("InjectMcp: %v", err)
	}
	// 只删掉定义旧条目的那些行（原来夹在中间的三个空行不属于条目，留着），
	// 再把标准写法的条目追加到末尾。
	want := "model = \"gpt-5\" # 顶部注释保留\n" +
		"\n" +
		"\n" +
		"\n" +
		"[profiles.fast]\n" +
		"model = \"o4-mini\"\n" +
		codexMcpEntryText
	assertCodexConfig(t, want)
	assertCodexMcpEntry(t, m)
}

func TestCodexRemoveKeepsOtherServersByteExact(t *testing.T) {
	m := newCodexManager(t)
	before := "# 第一个\n[mcp_servers.alpha]\ncommand = \"a\"   # 行尾注释\n\n"
	entry := "[mcp_servers.portico]\nurl = 'http://127.0.0.1:18100/mcp'\n[mcp_servers.portico.http_headers]\nAuthorization = 'Bearer portico'\n"
	after := "\n# 第二个\n[mcp_servers.beta]\nurl = \"https://example.com/mcp\"\nhttp_headers = { \"X-Key\" = \"v\" }\n"
	writeCodexConfig(t, before+entry+after)

	if err := m.RemoveMcp(); err != nil {
		t.Fatalf("RemoveMcp: %v", err)
	}
	assertCodexConfig(t, before+after)
	if ok, err := m.McpStatus(); err != nil || ok {
		t.Fatalf("移除后 McpStatus: %v, %v", ok, err)
	}
}

// 旧版本整份重写留下的格式（单引号、表之间有空行）要能被认出来：
// 内容一致时不写盘，移除时也只删条目自己的行。
func TestCodexLegacyRewrittenEntryIsRecognized(t *testing.T) {
	m := newCodexManager(t)
	legacy := "model = 'gpt-5'\n" +
		"\n" +
		"[mcp_servers.portico]\n" +
		"url = 'http://127.0.0.1:18100/mcp'\n" +
		"\n" +
		"[mcp_servers.portico.http_headers]\n" +
		"Authorization = 'Bearer portico'\n"
	writeCodexConfig(t, legacy)

	freezeCodexDir(t)
	if err := m.InjectMcp(); err != nil {
		t.Fatalf("内容一致时不应写盘: %v", err)
	}
	assertCodexConfig(t, legacy)
	if err := os.Chmod(filepath.Dir(codexConfigPath(t)), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := m.RemoveMcp(); err != nil {
		t.Fatalf("RemoveMcp: %v", err)
	}
	assertCodexConfig(t, "model = 'gpt-5'\n\n\n")
}

func TestCodexRemoveWithoutEntryDoesNotWrite(t *testing.T) {
	seeds := map[string]string{
		"没有任何 MCP":          "# 注释\nmodel = \"gpt-5\"\n",
		"只有别的服务":            "[mcp_servers.other]\ncommand = \"x\"\n",
		"mcp_servers 不是表":   "mcp_servers = 1\n",
		"用户留的空 mcp_servers": "[mcp_servers]\n# 以后再加\n",
	}
	for name, seed := range seeds {
		t.Run(name, func(t *testing.T) {
			m := newCodexManager(t)
			writeCodexConfig(t, seed)
			freezeCodexDir(t)
			if err := m.RemoveMcp(); err != nil {
				t.Fatalf("没有条目时 RemoveMcp 应为 no-op: %v", err)
			}
			assertCodexConfig(t, seed)
		})
	}
}

// mcp_servers 被写成了非表的值：无法安全放入条目，报错且不改写文件。
func TestCodexInjectRefusesNonTableServers(t *testing.T) {
	m := newCodexManager(t)
	seed := "mcp_servers = 1 # 写错了\n"
	writeCodexConfig(t, seed)
	if err := m.InjectMcp(); err == nil {
		t.Fatal("mcp_servers 不是表时应报错")
	}
	assertCodexConfig(t, seed)
}
