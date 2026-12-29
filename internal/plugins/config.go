package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

func (pub *publication) config(in Import) ([]Draft, error) {
	const max = 8 << 20
	text := in.Config
	root := ""
	if path := strings.TrimSpace(in.Source.Location); path != "" {
		if text != "" || !filepath.IsAbs(path) {
			return nil, errors.New("invalid_config · path")
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, errors.New("invalid_config · path")
		}
		info, err := os.Stat(real)
		if err != nil || !info.Mode().IsRegular() || info.Size() > max {
			return nil, errors.New("invalid_config · path")
		}
		raw, err := os.ReadFile(real)
		if err != nil {
			return nil, errors.New("invalid_config · path")
		}
		text = string(raw)
		root = filepath.Dir(real)
		pub.Kind = "third"
		pub.Source = d.Input{Kind: "config", Location: real}
	}
	var parsed any
	if len(text) > max || yaml.Unmarshal([]byte(text), &parsed) != nil {
		return nil, errors.New("invalid_config · JSON/YAML")
	}
	raw, err := json.Marshal(parsed)
	if err != nil {
		return nil, errors.New("invalid_config")
	}
	var cfg struct {
		Name         *string
		Version      string
		MCPServers   json.RawMessage
		CodexServers json.RawMessage `json:"mcp_servers"`
		Skills       []json.RawMessage
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return nil, errors.New("invalid_config · name/version/mcpServers/skills")
	}
	// 兼容旧版粘贴导入，省略名称时沿用表单名称或资源标题。
	if cfg.Name != nil {
		pub.Name = strings.TrimSpace(*cfg.Name)
	}
	if (cfg.Name != nil || root != "") && pub.Name == "" {
		return nil, errors.New("empty_name · name")
	}
	pub.Version = cfg.Version
	if cfg.MCPServers != nil && cfg.CodexServers != nil {
		return nil, errors.New("duplicate_resource · mcpServers")
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = cfg.CodexServers
	}
	if cfg.MCPServers != nil {
		if err = pub.servers(cfg.MCPServers); err != nil {
			return nil, err
		}
	}
	var list []Draft
	size := 0
	for i, entry := range cfg.Skills {
		var rel string
		if json.Unmarshal(entry, &rel) == nil {
			if root == "" || rel == "" {
				return nil, fmt.Errorf("invalid_config · skills[%d]/SKILL.md", i)
			}
			name, b, err := skills.ReadDeclaredSkill(root, rel)
			if err != nil {
				return nil, fmt.Errorf("invalid_skill · skills[%d]/SKILL.md", i)
			}
			for _, f := range b {
				size += len(f.Data)
			}
			if size > 32<<20 {
				return nil, errors.New("invalid_config · skills")
			}
			if _, ok := pub.Items["skill/"+name]; ok {
				return nil, errors.New("duplicate_resource · skills")
			}
			if err = pub.put("skill", name, name, payload{Bundle: b}); err != nil {
				return nil, err
			}
		} else {
			var v Draft
			if json.Unmarshal(entry, &v) != nil || v.Server != nil {
				return nil, fmt.Errorf("invalid_skill · skills[%d]", i)
			}
			list = append(list, v)
		}
	}
	return list, nil
}
