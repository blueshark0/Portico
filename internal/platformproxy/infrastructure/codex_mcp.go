package infrastructure

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"

	"github.com/pelletier/go-toml/v2"
)

// Codex 配置不展开环境变量，静态鉴权头只写入本地中继的占位令牌。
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

// 各字段写入后必须与校验用的完整条目等价。
type codexMcpField struct {
	path []string
	raw  string
}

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

// InjectMcp 独立于模型代理开关。条目内容等价时跳过写入，解析失败时拒绝覆盖。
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

// RemoveMcp 保留用户写的空父表头，文件或条目缺失时跳过写入。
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

func (m *CodexManager) injectMcpEntry(data []byte) ([]byte, error) {
	matches, err := m.mcpEntryMatches(data)
	if err != nil {
		return nil, err
	}
	if matches {
		return data, nil
	}

	// 优先原位修改，保留注释、键的顺序和其他字段的引号风格。
	if updated, err := m.setMcpEntryFields(data); err == nil {
		if ok, err := m.mcpEntryMatches(updated); err == nil && ok {
			return updated, nil
		}
	}

	// 整个条目归网关管理，含额外键或无法逐字段修复时可以重建。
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
	return setCodexMcpEntryFields(data, codexMcpEntryPath, m.mcpEndpoint(), "")
}

func setCodexMcpEntryFields(data []byte, path []string, endpoint, binding string) ([]byte, error) {
	fields := []codexMcpField{
		{path: appendTOMLPath(path, "url"), raw: strconv.Quote(endpoint)},
		{path: appendTOMLPath(path, "http_headers", "Authorization"), raw: strconv.Quote(codexMcpAuthorization)},
	}
	if binding != "" {
		fields = append(fields, codexMcpField{path: appendTOMLPath(path, "http_headers", "X-Portico-Binding"), raw: strconv.Quote(binding)})
	}
	updated := data
	var err error
	for _, field := range fields {
		updated, err = applyTOMLFieldEdit(updated, field.path, field.raw, true)
		if err != nil {
			return nil, err
		}
	}
	return updated, nil
}

// 比较解析结果，忽略引号风格以及标准表和内联表的写法差异。
func (m *CodexManager) mcpEntryMatches(data []byte) (bool, error) {
	raw := make(map[string]any)
	if err := toml.Unmarshal(data, &raw); err != nil {
		return false, err
	}
	servers, _ := raw["mcp_servers"].(map[string]any)
	return reflect.DeepEqual(servers[mcpEntryName], m.mcpEntryPayload()), nil
}

// 解析结果只用于查询。整份回写会丢失注释，网关条目之外的内容必须逐字节保留。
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
