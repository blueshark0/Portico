package infrastructure

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"

	"github.com/pelletier/go-toml/v2"
)

// Codex 的 MCP 条目写入 ~/.codex/config.toml 的 [mcp_servers.portico]。
// 注意 config.toml 不做环境变量插值，所以鉴权头用静态 http_headers 而不是
// bearer_token_env_var——占位 token 不是真密钥，静态写入最简单可靠。
//
// config.toml 是用户手写的文件。这里只增删网关自己的条目，条目之外的内容
// （注释、键顺序、字符串写法、空行）逐字节保留：绝不能把整份文件解析成 map
// 再重新序列化，那会丢掉注释并重排、改写所有内容。

const codexMcpAuthorization = "Bearer " + codexTokenValue

var codexMcpEntryPath = []string{"mcp_servers", mcpEntryName}

func (m *CodexManager) mcpEntryPayload() map[string]any {
	return map[string]any{
		"url": m.mcpEndpoint(),
		"http_headers": map[string]any{
			"Authorization": codexMcpAuthorization,
		},
	}
}

func (m *CodexManager) mcpEndpoint() string {
	return m.baseURL() + "/mcp"
}

// codexMcpField 是条目里由网关写入的一个标量字段；全部字段合起来必须与
// mcpEntryPayload 等价。
type codexMcpField struct {
	path []string
	raw  string
}

func (m *CodexManager) mcpEntryFields() []codexMcpField {
	return []codexMcpField{
		{path: appendTOMLPath(codexMcpEntryPath, "url"), raw: strconv.Quote(m.mcpEndpoint())},
		{path: appendTOMLPath(codexMcpEntryPath, "http_headers", "Authorization"), raw: strconv.Quote(codexMcpAuthorization)},
	}
}

// McpStatus 报告网关 MCP 条目是否已注入 config.toml。
func (m *CodexManager) McpStatus() (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	raw, err := m.readRawConfig()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	servers, _ := raw["mcp_servers"].(map[string]any)
	_, ok := servers[mcpEntryName]
	return ok, nil
}

// InjectMcp 外科式注入 MCP 条目（幂等：内容一致则跳过写盘）。
// 与模型代理的 Enable/Disable 完全解耦，由用户在前端显式触发。
func (m *CodexManager) InjectMcp() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	settingsPath, err := m.configPath()
	if err != nil {
		return err
	}
	data, _, err := readConfigFile(settingsPath, nil)
	if err != nil {
		return err
	}
	updated, err := m.injectMcpEntry(data)
	if err != nil {
		return err
	}
	return writeConfigFileIfChanged(settingsPath, data, updated)
}

// RemoveMcp 外科式移除 MCP 条目；条目不存在或文件不存在均为 no-op。
// 用户自己写的空 [mcp_servers] 表头不属于网关，移除条目后原样留着。
func (m *CodexManager) RemoveMcp() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	settingsPath, err := m.configPath()
	if err != nil {
		return err
	}
	data, existed, err := readConfigFile(settingsPath, nil)
	if err != nil {
		return err
	}
	if !existed {
		return nil
	}
	updated, err := removeTOMLSubtree(data, codexMcpEntryPath)
	if err != nil {
		return fmt.Errorf("移除 Codex MCP 条目失败: %w", err)
	}
	return writeConfigFileIfChanged(settingsPath, data, updated)
}

// injectMcpEntry 返回注入条目后的文档；条目已与期望一致时原样返回 data。
// TOML 解析失败时返回错误而不是覆盖损坏文件。
func (m *CodexManager) injectMcpEntry(data []byte) ([]byte, error) {
	matches, err := m.mcpEntryMatches(data)
	if err != nil {
		return nil, err
	}
	if matches {
		return data, nil
	}

	// 常见情况：条目不存在，或只是受管字段的值变了。逐字段写入即可，已有
	// 条目原位修改，不动它在文件里的位置和周围的内容。
	if updated, err := m.setMcpEntryFields(data); err == nil {
		if ok, err := m.mcpEntryMatches(updated); err == nil && ok {
			return updated, nil
		}
	}

	// 条目里混进了不属于网关的键，或写成了没法逐字段修正的形态。条目归
	// 网关所有：整条移除后重新写入，保证结果与期望完全一致。
	cleared, err := removeTOMLSubtree(data, codexMcpEntryPath)
	if err != nil {
		return nil, fmt.Errorf("重置 Codex MCP 条目失败: %w", err)
	}
	updated, err := m.setMcpEntryFields(cleared)
	if err != nil {
		return nil, fmt.Errorf("写入 Codex MCP 条目失败: %w", err)
	}
	ok, err := m.mcpEntryMatches(updated)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("写入 Codex MCP 条目后内容与期望不一致，放弃写盘")
	}
	return updated, nil
}

func (m *CodexManager) setMcpEntryFields(data []byte) ([]byte, error) {
	updated := data
	var err error
	for _, field := range m.mcpEntryFields() {
		updated, err = applyTOMLFieldEdit(updated, field.path, field.raw, true)
		if err != nil {
			return nil, err
		}
	}
	return updated, nil
}

// mcpEntryMatches 判断文档里的条目是否与期望内容在语义上完全一致
// （不区分字符串引号风格、标准表还是内联表）。
func (m *CodexManager) mcpEntryMatches(data []byte) (bool, error) {
	raw := make(map[string]any)
	if err := toml.Unmarshal(data, &raw); err != nil {
		return false, err
	}
	servers, _ := raw["mcp_servers"].(map[string]any)
	return reflect.DeepEqual(servers[mcpEntryName], m.mcpEntryPayload()), nil
}

// readRawConfig 把 config.toml 读成 raw map，只用于读取判断，不用于回写。
func (m *CodexManager) readRawConfig() (map[string]any, error) {
	settingsPath, err := m.configPath()
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil, err
	}
	raw := make(map[string]any)
	if err := toml.Unmarshal(content, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}
