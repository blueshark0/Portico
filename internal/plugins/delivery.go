package plugins

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
	m "portico/internal/mcpgateway/domain"
	proxy "portico/internal/platformproxy/infrastructure"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

func (s *Service) entry(r Resource, c, token string) proxy.PluginEntry {
	return proxy.PluginEntry{Home: s.home, Client: c, Name: r.target(c), Endpoint: s.endpoint, Binding: token}
}
func (s *Service) inspect(r Resource, c string) (string, error) {
	if r.Kind == "mcp" {
		return s.entry(r, c, "").Digest()
	}
	return (skills.Store{Home: s.home}).SkillDigest(c + "/" + r.Name)
}
func (s *Service) status(st *library, p *Plugin, r Resource, c string) string {
	rec := st.Written[key(r.ID, c)]
	want := p.Enabled.Has(c) && r.Selected.Has(c)
	if !want && rec.ID == "" {
		return "off"
	}
	cur, err := s.inspect(r, c)
	switch {
	case err != nil:
		return "failed"
	case cur != "" && cur != rec.Digest:
		return "conflict"
	case st.Failures[key(r.ID, c)] != "":
		return "failed"
	case !want || cur == "":
		return "retry"
	case r.Kind == "mcp" && s.agg != nil:
		if s.agg.Verified(rec.Binding) {
			return "effective"
		}
		return s.agg.BoundStatus(rec.Binding)
	case r.Kind == "skill" && cur != st.Data[r.ID].digest():
		return "retry"
	}
	return "pending"
}
func (s *Service) bind(st *library) {
	if s.agg == nil {
		return
	}
	entries := map[string]m.McpServer{}
	// 确认客户端文件仍然属于此项。即使用户修改过文件，关闭也要立即吊销旧绑定。
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			if r.Kind != "mcp" {
				continue
			}
			for _, c := range clients {
				rec := st.Written[key(r.ID, c)]
				if !p.Enabled.Has(c) || !r.Selected.Has(c) || rec.Binding == "" || rec.ID != r.ID || rec.Key != c+"/"+r.target(c) {
					continue
				}
				cur, err := s.inspect(r, c)
				if err == nil && cur != "" && cur == rec.Digest {
					if rec.Server != nil {
						entries[rec.Binding] = *rec.Server
					} else if v := st.Data[r.ID]; v.Server != nil {
						entries[rec.Binding] = *v.Server
					}
				}
			}
		}
	}
	s.agg.Bind(entries)
}
func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err == nil {
		s.bind(st)
	}
	return err
}
func (s *Service) view(st *library, focus string, notes []string) Catalog {
	for i := range st.Plugins {
		p := &st.Plugins[i]
		for j, r := range p.Resources {
			r.Status = map[string]string{}
			r.Issues = map[string]string{}
			for _, c := range clients {
				r.Status[c] = s.status(st, p, r, c)
				k := key(r.ID, c)
				set(&r.Written, c, st.Written[k].ID != "")
				r.Issues[c] = st.Failures[k]
			}
			p.Resources[j] = r
		}
	}
	return Catalog{Existing: s.existing(st), Sections: st.Sections, Plugins: st.Plugins, Instructions: st.Instructions, Focus: focus, Notices: notes}
}
func (s *Service) List() (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	s.bind(st)
	return s.view(st, "", nil), nil
}

// 每次只提交一个端的一项资源。目标文件成功后保存回执，失败时还原旧回执。
func (s *Service) deliver(st *library, r Resource, c string, want bool) error {
	k := key(r.ID, c)
	prev, ok := st.Written[k]
	if !want && !ok {
		return nil
	}
	dest := c + "/" + r.target(c)
	if ok && (prev.ID != r.ID || prev.Key != dest) {
		return proxy.ErrEntryConflict
	}
	if want {
		for other, v := range st.Written {
			if k != other && v.Key == dest && (v.Binding != "") == (r.Kind == "mcp") {
				return proxy.ErrEntryConflict
			}
		}
	}
	next := receipt{ID: r.ID, Key: dest, Binding: prev.Binding}
	save := func(digest string) error {
		if want {
			next.Digest = digest
			next.Server = st.Data[r.ID].Server
			next.Files = fingerprints(st.Data[r.ID].Bundle)
			st.Written[k] = next
		} else {
			delete(st.Written, k)
		}
		err := s.persist(st)
		if err != nil {
			if ok {
				st.Written[k] = prev
			} else {
				delete(st.Written, k)
			}
		}
		return err
	}
	if r.Kind == "mcp" {
		if next.Binding == "" {
			next.Binding = uuid.NewString()
		}
		return s.entry(r, c, next.Binding).Commit(prev.Digest, want, save)
	}
	store := skills.Store{Home: s.home}
	current, err := store.SkillDigest(dest)
	if err != nil {
		return err
	}
	if current != "" && current != prev.Digest {
		return proxy.ErrEntryConflict
	}
	state := d.State{Installed: map[string]string{}, Bundles: map[string]d.Bundle{}}
	if ok {
		state.Installed[dest] = prev.Digest
	}
	desired := map[string]string{}
	if want {
		v := st.Data[r.ID]
		desired[dest] = v.digest()
		state.Bundles[desired[dest]] = v.Bundle
	}
	return store.CommitFiles(&state, d.Instructions{}, desired, func() error {
		actual, e := store.SkillDigest(dest)
		if e != nil {
			return e
		}
		if actual != desired[dest] || state.Installed[dest] != desired[dest] {
			return proxy.ErrEntryConflict
		}
		return save(desired[dest])
	})
}

func (s *Service) attempt(st *library, r Resource, c string, want bool) error {
	k := key(r.ID, c)
	delete(st.Failures, k)
	err := s.deliver(st, r, c, want)
	if err != nil {
		reason := "ioError"
		if errors.Is(err, proxy.ErrEntryConflict) {
			reason = "conflict"
		} else if errors.Is(err, os.ErrPermission) {
			reason = "permission"
		}
		st.Failures[k] = reason
	}
	return err
}

func deliveryNotice(client, name string, err error) string {
	reason := "failed"
	if errors.Is(err, proxy.ErrEntryConflict) {
		reason = "conflict"
	}
	return fmt.Sprintf("%s/%s · %s", client, name, reason)
}

func (s *Service) commit(st *library, p *Plugin, onlyID, client string) (Catalog, error) {
	if err := s.persist(st); err != nil {
		return Catalog{}, err
	}
	var notes []string
	for _, r := range p.Resources {
		if onlyID != "" && r.ID != onlyID {
			continue
		}
		for _, c := range clients {
			if client != "" && client != c {
				continue
			}
			want := p.Enabled.Has(c) && r.Selected.Has(c)
			if err := s.attempt(st, r, c, want); err != nil {
				notes = append(notes, deliveryNotice(c, r.target(c), err))
			}
		}
	}
	if err := s.persist(st); err != nil {
		return Catalog{}, err
	}
	s.bind(st)
	return s.view(st, p.ID, notes), nil
}

func (s *Service) Switch(id, rid, c string, on bool) (Catalog, error) {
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
	if p == nil || c != "claude" && c != "codex" {
		return Catalog{}, errors.New("invalid_target")
	}
	if rid == "" {
		if on && !p.any(c) {
			return Catalog{}, errors.New("choose")
		}
		set(&p.Enabled, c, on)
	} else {
		r := p.item(rid)
		if r == nil {
			return Catalog{}, errors.New("invalid_target")
		}
		if p.any(c) && !p.Enabled.Has(c) {
			return Catalog{}, errors.New("paused")
		}
		p.selectItem(r, c, on)
	}
	return s.commit(st, p, rid, c)
}
func (s *Service) Retry(id, rid, c string) (Catalog, error) {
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
	if p.item(rid) == nil || c != "claude" && c != "codex" {
		return Catalog{}, errors.New("invalid_target")
	}
	switch s.status(st, p, *p.item(rid), c) {
	case "failed", "retry", "conflict", "needs_auth":
	default:
		return s.view(st, id, nil), nil
	}
	if s.agg != nil {
		if srv := st.Data[rid].Server; srv != nil && s.agg.BoundStatus(st.Written[key(rid, c)].Binding) == "failed" {
			s.agg.Reconnect(srv.ID)
		}
	}
	return s.commit(st, p, rid, c)
}
func (s *Service) Instructions(v d.Instructions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	if strings.TrimSpace(v.Text) == "" && v.Clients.Any() {
		return errors.New("empty_instructions")
	}
	if !v.Clients.Any() {
		return errors.New("invalid_target")
	}
	// 每端有各自的受管段落。未选中的端不参加替换、删除或回退。
	var write func(int) error
	write = func(i int) error {
		if i == len(clients) {
			st.Instructions = v
			return s.persist(st)
		}
		c := clients[i]
		if !v.Clients.Has(c) || st.Sections[c] == v.Text {
			return write(i + 1)
		}
		old := d.Instructions{Text: st.Sections[c]}
		set(&old.Clients, c, old.Text != "")
		next := d.Instructions{Text: v.Text}
		set(&next.Clients, c, true)
		st.Sections[c] = v.Text
		return (skills.Store{Home: s.home}).CommitFiles(&d.State{Instructions: next}, old, nil, func() error { return write(i + 1) })
	}
	return write(0)
}

// 独立网关继续使用 portico 条目，不把旧的、无法证实归属的条目视为自己创建的。
func (s *Service) IndependentGateway(client string, enable bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if client != "claude" && client != "codex" {
		return errors.New("invalid_target")
	}
	st, err := s.load()
	if err != nil {
		return err
	}
	if st.Gateway == nil {
		st.Gateway = map[string]string{}
	}
	entry := s.entry(Resource{Name: "portico"}, client, "")
	return entry.Commit(st.Gateway[client], enable, func(digest string) error {
		st.Gateway[client] = digest
		return s.persist(st)
	})
}
