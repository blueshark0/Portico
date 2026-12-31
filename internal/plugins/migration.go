package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

// SQLite 仍是旧服务的唯一配置源。插件库仅引用正 ID 并保存核对用的摘要。
type LegacyStore interface {
	List(context.Context) ([]m.McpServer, error)
	SetEnabled(context.Context, int64, bool) error
	Save(context.Context, m.McpServer) (m.McpServer, error)
	Delete(context.Context, int64) error
}

func (s *Service) load() (*library, error) {
	st, err := s.readCatalog()
	if err == nil && st.Schema >= 2 && st.Schema < catalogSchema {
		for i := range st.Plugins {
			p := &st.Plugins[i]
			if p.Removing != nil && p.Removing.ResourceID == "" && slices.ContainsFunc(p.Resources, func(r Resource) bool { return r.Origin == "personal" }) {
				p.Removing = nil
			}
		}
		err = s.persist(st)
	}
	if err != nil || s.Legacy == nil {
		return st, err
	}
	servers, err := s.Legacy.List(context.Background())
	if err != nil {
		return nil, err
	}
	st.legacy = map[int64]m.McpServer{}
	for _, srv := range servers {
		if srv.ID > 0 {
			st.legacy[srv.ID] = srv
		}
	}
	changed := false
	known := map[int64]bool{}
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			if r.LegacyID == 0 {
				continue
			}
			known[r.LegacyID] = true
			v := st.Data[r.ID]
			if !v.LegacySyncing {
				continue
			}
			// 写入 SQLite 后进程可能在回执落盘前退出。只补齐有意图标记、身份和目标都匹配的回执。
			want := p.Enabled && r.Selected
			srv, ok := st.legacy[r.LegacyID]
			if ok && p.Removing == nil && p.Pending == nil && r.Pending == nil && v.LegacyEnabled != want &&
				srv.Enabled == want && srv.Name == r.Name && srv.Fingerprint() == v.Baseline {
				v.LegacyEnabled = want
				for _, c := range clients {
					delete(st.Failures, key(r.ID, c))
				}
			}
			v.LegacySyncing = false
			st.Data[r.ID] = v
			changed = true
		}
	}
	for _, srv := range servers {
		if srv.ID <= 0 || st.Unmanaged[srv.ID] || known[srv.ID] || srv.Validate() != nil {
			continue
		}
		p := Plugin{ID: uuid.NewString(), Kind: "custom", Enabled: true}
		name := srv.Name
		for n := 2; st.rename(&p, name) != nil; n++ {
			name = fmt.Sprintf("%s (%d)", srv.Name, n)
		}
		r := Resource{ID: uuid.NewString(), Kind: "mcp", Origin: "custom", LegacyID: srv.ID, Name: srv.Name, Title: srv.Name, Selected: srv.Enabled, Endpoint: endpointHint(payload{Server: &srv})}
		st.Data[r.ID] = payload{Baseline: srv.Fingerprint(), LegacyEnabled: srv.Enabled}
		p.Resources = []Resource{r}
		st.Plugins = append(st.Plugins, p)
		changed = true
	}
	if changed {
		err = s.persist(st)
	}
	return st, err
}

// 旧版回执只允许操作对应客户端、对应资源的原始模板。真实文件另由 Commit 复核。
func (s *Service) validReceipts(st *library) bool {
	for c, digest := range st.Gateway {
		if c != "claude" && c != "codex" {
			return false
		}
		if digest != "" {
			want, err := s.entry(Resource{Name: "portico"}, c, "").ExpectedDigest()
			if err != nil || digest != want {
				return false
			}
		}
	}
	bindings := map[string]bool{}
	destinations := map[string]bool{}
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			for _, c := range clients {
				rec, ok := st.Written[key(r.ID, c)]
				if !ok {
					continue
				}
				dest := r.Kind + "/" + rec.Key
				if rec.ID != r.ID || rec.Key != c+"/"+r.target(c) || rec.Digest == "" || destinations[dest] {
					return false
				}
				destinations[dest] = true
				if r.Kind == "skill" {
					if rec.Binding != "" || rec.Server != nil || st.Schema >= 4 && rec.Digest != linkReceipt(r.ID) {
						return false
					}
					continue
				}
				if r.LegacyID != 0 || rec.Binding == "" || bindings[rec.Binding] {
					return false
				}
				bindings[rec.Binding] = true
				probe := *st.Data[r.ID].Server
				probe.Name = r.target(c)
				if strings.EqualFold(probe.Name, "portico") || probe.Validate() != nil {
					return false
				}
				// 修改 OAuth 身份会分配更小的负 ID，尚未撤回的快照可能保留此前的 ID。
				if old := rec.Server; old != nil && (old.Name != r.Name || old.ID >= 0 || old.ID < probe.ID || old.Validate() != nil) {
					return false
				}
				want, err := s.entry(r, c, rec.Binding).ExpectedDigest()
				if err != nil || rec.Digest != want {
					return false
				}
			}
		}
	}
	return len(destinations) == len(st.Written)
}

func (st *library) legacyServer(r Resource) (m.McpServer, bool) {
	srv, ok := st.legacy[r.LegacyID]
	v := st.Data[r.ID]
	return srv, ok && srv.Name == r.Name && srv.Fingerprint() == v.Baseline && srv.Enabled == v.LegacyEnabled
}

func (s *Service) editLegacy(st *library, p *Plugin, prev *Resource, r Resource, data payload, ref string) (Catalog, error) {
	old, ok := st.legacyServer(*prev)
	if !ok || data.Server == nil {
		return Catalog{}, errors.New("conflict")
	}
	srv := *data.Server
	srv.ID, srv.Position, srv.Enabled = old.ID, old.Position, p.Enabled && r.Selected
	if ref != "" && (s.OAuth == nil || s.OAuth.ValidateDraft(ref, srv) != nil) {
		return Catalog{}, errors.New("needs_auth")
	}
	saved, err := s.Legacy.Save(context.Background(), srv)
	if err != nil {
		return Catalog{}, err
	}
	r.ID, r.LegacyID = prev.ID, old.ID
	*prev = r
	// SQLite 将 nil 集合存为 [] 或 {}，回读后再保存指纹。
	rows, err := s.Legacy.List(context.Background())
	if err != nil {
		return Catalog{}, err
	}
	for _, row := range rows {
		if row.ID == old.ID {
			saved = row
			break
		}
	}
	st.legacy[old.ID] = saved
	st.Data[r.ID] = payload{Baseline: saved.Fingerprint(), LegacyEnabled: saved.Enabled}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	if ref != "" {
		if err = s.OAuth.CommitDraft(ref, saved); err != nil {
			return Catalog{}, err
		}
		s.OAuth.CancelDraft(ref)
		if s.agg != nil {
			s.agg.Reconnect(saved.ID)
		}
	}
	return s.commit(st, p, r.ID, "")
}

// 只转换两个已知的选择字段，保留原始载荷、授权标识与历史写入回执。
func decodeCatalog(data []byte, st *library) error {
	invalid := errors.New("invalid_catalog")
	var envelope struct {
		Schema  int
		Plugins []json.RawMessage
	}
	if json.Unmarshal(data, &envelope) != nil || envelope.Schema < 1 || envelope.Schema > catalogSchema {
		return invalid
	}
	if envelope.Schema == 1 {
		type object = map[string]json.RawMessage
		upgrade := func(obj object, field string) error {
			raw := obj[field]
			if string(raw) == "false" || string(raw) == "true" {
				return nil
			}
			var old d.Clients
			if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &old) != nil {
				return invalid
			}
			if old.Claude != old.Codex {
				obj["pending"] = raw
			}
			obj[field], _ = json.Marshal(old.Claude && old.Codex)
			return nil
		}
		for i, raw := range envelope.Plugins {
			var p object
			var resources []object
			if json.Unmarshal(raw, &p) != nil || upgrade(p, "enabled") != nil || json.Unmarshal(p["resources"], &resources) != nil {
				return invalid
			}
			for _, r := range resources {
				if upgrade(r, "selected") != nil {
					return invalid
				}
			}
			p["resources"], _ = json.Marshal(resources)
			envelope.Plugins[i], _ = json.Marshal(p)
		}
		var root object
		if json.Unmarshal(data, &root) != nil {
			return invalid
		}
		root["Plugins"], _ = json.Marshal(envelope.Plugins)
		delete(root, "plugins")
		data, _ = json.Marshal(root)
	}
	if json.Unmarshal(data, st) != nil || st.Next > 0 || st.Plugins == nil {
		return invalid
	}
	ids := map[string]bool{}
	servers := map[int64]bool{}
	for _, p := range st.Plugins {
		if !d.ValidName(p.ID) || p.ID == "skills" || p.ID == "bundles" || ids[p.ID] || strings.TrimSpace(p.Name) == "" {
			return invalid
		}
		ids[p.ID] = true
		skillNames := map[string]bool{}
		for _, r := range p.Resources {
			v, ok := st.Data[r.ID]
			if !ok || r.ID == "" || ids[r.ID] || r.Name == "" {
				return invalid
			}
			ids[r.ID] = true
			switch r.Kind {
			case "mcp":
				if v.Bundle != nil || v.BundleDigest != "" {
					return invalid
				}
				id := r.LegacyID
				if id == 0 {
					if v.Server == nil || v.Server.ID >= 0 || v.Server.ID < st.Next || v.Server.Name != r.Name || v.Server.Validate() != nil {
						return invalid
					}
					if v.Override != nil && (r.Origin != "source" || !v.validOverride()) {
						return invalid
					}
					if v.OAuthOverride != nil && (r.Origin != "source" || clientInfo(v.effectiveServer()) == nil || v.effectiveServer().Validate() != nil) {
						return invalid
					}
					id = v.Server.ID
				} else if id < 0 || v.Server != nil || v.Baseline == "" {
					return invalid
				}
				if servers[id] {
					return invalid
				}
				servers[id] = true
			case "skill":
				name := strings.ToLower(r.Name)
				if skillNames[name] {
					return invalid
				}
				skillNames[name] = true
				if !d.ValidName(r.ID) || !d.ValidName(r.Name) || v.Server != nil || r.LegacyID != 0 {
					return invalid
				}
				if st.Schema >= 3 {
					if v.Bundle != nil || !skills.ValidBundleDigest(v.BundleDigest) {
						return invalid
					}
				} else if v.BundleDigest != "" {
					return invalid
				}
			default:
				return invalid
			}
		}
	}
	if len(st.Data) != len(ids)-len(st.Plugins) {
		return invalid
	}
	return nil
}

func (p Plugin) enabledFor(r Resource, c string) bool {
	enabled, selected := p.Enabled, r.Selected
	if p.Pending != nil {
		enabled = p.Pending.Has(c)
	}
	if r.Pending != nil {
		selected = r.Pending.Has(c)
	}
	return enabled && selected
}
