package plugins

import (
	"errors"
	"maps"
	m "portico/internal/mcpgateway/domain"
	proxy "portico/internal/platformproxy/infrastructure"
	"strings"
)

func (r Resource) target(c string) string {
	if r.Kind == "mcp" && r.Aliases[c] != "" {
		return r.Aliases[c]
	}
	return r.Name
}

// 已写入且仍有所有权的连接不能直接改键，避免孤立条目。
func (s *Service) setAlias(st *library, r *Resource, c, name string) error {
	if r == nil || r.Kind != "mcp" || c != "claude" && c != "codex" {
		return errors.New("invalid_target")
	}
	name = strings.TrimSpace(name)
	probe := m.McpServer{Name: name, Type: m.ServerTypeHTTP, URL: s.endpoint}
	if probe.Validate() != nil || strings.EqualFold(name, "portico") {
		return errors.New("invalid_server")
	}
	k := key(r.ID, c)
	if prev, ok := st.Written[k]; ok {
		cur, err := s.inspect(*r, c)
		if err != nil {
			return err
		}
		if cur == prev.Digest {
			return proxy.ErrEntryConflict
		}
	}
	next := *r
	next.Aliases = maps.Clone(r.Aliases)
	if next.Aliases == nil {
		next.Aliases = map[string]string{}
	}
	next.Aliases[c] = name
	if cur, err := s.inspect(next, c); err != nil || cur != "" {
		return proxy.ErrEntryConflict
	}
	for other, v := range st.Written {
		if other != k && v.Binding != "" && v.Key == c+"/"+name {
			return proxy.ErrEntryConflict
		}
	}
	delete(st.Written, k)
	delete(st.Failures, k)
	*r = next
	return nil
}
func (s *Service) Alias(id, rid, c, name string) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	p := st.find(id)
	if p != nil && p.Removing != nil {
		return Catalog{}, errors.New("unfinished")
	}
	if err = s.setAlias(st, p.item(rid), c, name); err != nil {
		return Catalog{}, err
	}
	return s.commit(st, p, rid, c)
}

func (s *Service) PreviewAlias(token, rid, c, name string) (Preview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan := s.pending
	if plan == nil || plan.preview.Token != token || plan.preview.Update {
		return Preview{}, errors.New("stale")
	}
	st, err := s.load()
	if err != nil {
		return Preview{}, err
	}
	r := plan.preview.Plugin.item(rid)
	if err = s.setAlias(st, r, c, name); err != nil {
		return Preview{}, err
	}
	delete(r.Status, c)
	return plan.preview, nil
}
