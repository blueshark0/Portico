package infrastructure

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tidwall/gjson"
)

// mcpEntryName 注入到各 CLI 配置中的 MCP 条目名，CLI 内工具显示为
// mcp__portico__<工具名>。
const mcpEntryName = "portico"

// claudeConfigFileName 是 Claude Code 的用户级配置文件（home 根下，
// 注意不是 ~/.claude/ 目录），顶层 mcpServers 即 user scope，全项目生效
// 且无需逐项目批准。
const claudeConfigFileName = ".claude.json"

// ~/.claude.json 里的 gjson 路径。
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

// claudeMcpEntry 是写入 mcpServers.portico 的条目；字段顺序即文件里的键顺序。
type claudeMcpEntry struct {
	Type    string            `json:"type"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

// mcpEntryRaw 返回条目的 JSON 原文。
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

// McpStatus 报告网关 MCP 条目是否已注入 ~/.claude.json。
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

// InjectMcp 外科式注入 MCP 条目。
//
// ~/.claude.json 是 Claude Code 持续写入的活文件（会话状态等），这里绝不
// 做整文件备份-恢复，也绝不把整份文件解析后重新序列化（那会重排所有键、
// 改写转义，并把超出浮点精度的整数写坏）。只对 mcpServers.portico 这一处
// 做原文字节级的编辑：解析失败拒绝覆盖、内容一致跳过写入、原子写避免半截
// 文件。残余的并发写 last-writer-wins 窗口可接受（最坏情况是条目被 CLI
// 覆写消失，用户在 UI 重新注入即可）。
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
	// 条目与期望在语义上一致时 applyJSONFieldEdits 原样返回 data（幂等，不写盘，
	// 缩小并发写冲突窗口）；否则整条替换，条目归网关所有。
	updated, err := applyJSONFieldEdits(data, []jsonFieldEdit{{Path: claudeMcpEntryPath, Raw: entry, Present: true}})
	if err != nil {
		return err
	}
	return writeConfigFileIfChanged(path, data, updated)
}

// RemoveMcp 外科式移除 MCP 条目；条目不存在或文件不存在均为 no-op。
// 移除后 mcpServers 若为空则一并删除：文件里原本没有这个键时，这样才能
// 还原成注入前的样子。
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

// validateClaudeConfig 确认文件是一个 JSON 对象；否则返回错误而不是覆盖损坏文件。
func validateClaudeConfig(path string, data []byte) error {
	if err := validateJSONObject(data); err != nil {
		return fmt.Errorf("解析 %s 失败（文件可能损坏），拒绝覆盖: %w", path, err)
	}
	return nil
}

func claudeMcpEntryExists(data []byte) bool {
	return gjson.GetBytes(data, claudeMcpServersPath).IsObject() && gjson.GetBytes(data, claudeMcpEntryPath).Exists()
}
