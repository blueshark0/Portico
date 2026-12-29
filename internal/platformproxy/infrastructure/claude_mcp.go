package infrastructure

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tidwall/gjson"
)

// Claude Code 按 mcp__<服务名>__<工具名> 构造工具名。
const mcpEntryName = "portico"

// Claude Code 从主目录下的用户配置读取顶层 MCP 服务，所有项目共享，无需逐个批准。
const claudeConfigFileName = ".claude.json"

const (
	claudeMcpServersPath = "mcpServers"
	claudeMcpEntryPath   = claudeMcpServersPath + "." + mcpEntryName
)

func (m *ClaudeManager) claudeConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, claudeConfigFileName), nil
}

func (m *ClaudeManager) mcpEndpoint() string {
	return m.baseURL() + "/mcp"
}

// 字段顺序决定新条目中 JSON 键的顺序。
type claudeMcpEntry struct {
	Type    string            `json:"type"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

func (m *ClaudeManager) mcpEntryRaw() (string, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(claudeMcpEntry{
		Type:    "http",
		URL:     m.mcpEndpoint(),
		Headers: map[string]string{"Authorization": "Bearer " + claudeAuthTokenValue},
	})
	if err != nil {
		return "", err
	}
	return string(bytes.TrimRight(buffer.Bytes(), "\n")), nil
}

func (m *ClaudeManager) McpStatus() (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	path, err := m.claudeConfigPath()
	if err != nil {
		return false, err
	}
	data, existed, err := readConfigFile(path, nil)
	if err != nil || !existed {
		return false, err
	}
	if err := validateClaudeConfig(path, data); err != nil {
		return false, err
	}
	return claudeMcpEntryExists(data), nil
}

// InjectMcp 只改网关条目，保留其他键的顺序、转义和大整数精度，解析失败时拒绝覆盖。
// Claude Code 也会写入会话状态。原子替换能保证文件完整，但并发写入仍可能互相覆盖。
func (m *ClaudeManager) InjectMcp() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	path, err := m.claudeConfigPath()
	if err != nil {
		return err
	}
	data, _, err := readConfigFile(path, []byte("{}\n"))
	if err != nil {
		return err
	}
	if err := validateClaudeConfig(path, data); err != nil {
		return err
	}
	entry, err := m.mcpEntryRaw()
	if err != nil {
		return err
	}
	// 网关管理整个条目，只有内容不等价时才整条替换。
	updated, err := applyJSONFieldEdits(data, []jsonFieldEdit{{Path: claudeMcpEntryPath, Raw: entry, Present: true}})
	if err != nil {
		return err
	}
	return writeConfigFileIfChanged(path, data, updated)
}

// RemoveMcp 在文件或条目缺失时跳过写入。移除后若没有其他服务，一并删除父键。
func (m *ClaudeManager) RemoveMcp() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	path, err := m.claudeConfigPath()
	if err != nil {
		return err
	}
	data, existed, err := readConfigFile(path, nil)
	if err != nil || !existed {
		return err
	}
	if err := validateClaudeConfig(path, data); err != nil {
		return err
	}
	if !claudeMcpEntryExists(data) {
		return nil
	}
	updated, err := applyJSONFieldEdits(data, []jsonFieldEdit{{Path: claudeMcpEntryPath, Present: false}})
	if err != nil {
		return err
	}
	updated, err = pruneJSONContainers(updated, []string{claudeMcpServersPath})
	if err != nil {
		return err
	}
	return writeConfigFileIfChanged(path, data, updated)
}

func validateClaudeConfig(path string, data []byte) error {
	if err := validateJSONObject(data); err != nil {
		return fmt.Errorf("解析 %s 失败（文件可能损坏），拒绝覆盖: %w", path, err)
	}
	return nil
}

func claudeMcpEntryExists(data []byte) bool {
	return gjson.GetBytes(data, claudeMcpServersPath).IsObject() && gjson.GetBytes(data, claudeMcpEntryPath).Exists()
}
