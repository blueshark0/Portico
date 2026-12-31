package plugins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	m "portico/internal/mcpgateway/domain"
	proxy "portico/internal/platformproxy/infrastructure"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

func (s *Service) entry(r Resource, c, token string) proxy.PluginEntry {
	return proxy.PluginEntry{Home: s.home, Client: c, Name: r.target(c), Endpoint: s.endpoint, Binding: token}
}
func linkReceipt(id string) string { return "link:" + id }

func (s *Service) inspect(plugin string, r Resource, c string) (string, error) {
	if r.Kind == "mcp" {
		return s.entry(r, c, "").Digest()
	}
	path, err := s.shared().ClientPath(c, r.Name, false)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, e := os.Readlink(path)
		if e != nil {
			return "", e
		}
		var expected string
		if plugin == "" {
			expected = filepath.Join(s.home, ".portico", "plugins", "skills", r.ID)
		} else {
			expected, e = s.shared().Path(plugin, r.Name)
		}
		if e == nil && target == expected {
			return linkReceipt(r.ID), nil
		}
	}
	return "external", nil
}

type statusChecks struct {
	connected map[string]bool
	skills    map[string]error
}

func newStatusChecks() statusChecks {
	return statusChecks{connected: map[string]bool{}, skills: map[string]error{}}
}

func (s *Service) status(st *library, p *Plugin, r Resource, c string, checks statusChecks) string {
	rec := st.Written[key(r.ID, c)]
	want := p.enabledFor(r, c)
	if r.Kind == "mcp" && p.Pending == nil && r.Pending == nil {
		if st.blocked(r) {
			return "gatewayConflict"
		}
		if reason := st.Failures[key(r.ID, c)]; reason != "" {
			if reason == "conflict" {
				return reason
			}
			return "failed"
		}
		id := r.LegacyID
		if id != 0 {
			srv, ok := st.legacyServer(r)
			if !ok {
				return "conflict"
			}
			if srv.Enabled != want {
				return "retry"
			}
		} else {
			id = st.Data[r.ID].Server.ID
		}
		if rec.Binding != "" {
			return "retry"
		}
		if !want {
			return "off"
		}
		if st.collides(r) {
			return "gatewayConflict"
		}
		if _, ok := checks.connected[c]; !ok {
			checks.connected[c] = s.connected(c)
		}
		if !checks.connected[c] {
			return "disconnected"
		}
		if s.agg != nil {
			return s.agg.SharedStatus(id, c)
		}
		return "pending"
	}
	if !want && rec.ID == "" {
		return "off"
	}
	cur, err := s.inspect(p.ID, r, c)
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
	case r.Kind == "skill":
		if _, ok := checks.skills[r.ID]; !ok {
			checks.skills[r.ID] = s.shared().Check(p.ID, r.Name)
		}
		if checks.skills[r.ID] != nil {
			return "failed"
		}
	}
	return "pending"
}
func (s *Service) bind(st *library) {
	if s.agg == nil {
		return
	}
	entries := map[string]m.McpServer{}
	shared := map[int64]m.McpServer{}
	// 即使用户改过客户端配置，停用时也必须撤销旧绑定。
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			if r.Kind != "mcp" || r.LegacyID != 0 || p.Removing != nil && (p.Removing.ResourceID == "" || p.Removing.ResourceID == r.ID) {
				continue
			}
			if p.Pending == nil && r.Pending == nil {
				if p.Enabled && r.Selected && !st.collides(r) {
					cfg := *st.Data[r.ID].effectiveServer()
					cfg.Enabled = true
					shared[cfg.ID] = cfg
				}
				continue
			}
			for _, c := range clients {
				rec := st.Written[key(r.ID, c)]
				if !p.enabledFor(r, c) || rec.Binding == "" || rec.ID != r.ID || rec.Key != c+"/"+r.target(c) {
					continue
				}
				cur, err := s.inspect(p.ID, r, c)
				if err == nil && cur != "" && cur == rec.Digest {
					if rec.Server != nil {
						entries[rec.Binding] = *rec.Server
					} else if v := st.Data[r.ID]; v.Server != nil {
						entries[rec.Binding] = *v.effectiveServer()
					}
				}
			}
		}
	}
	s.agg.Publish(shared, entries)
}
func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	// 仅撤回与回执相符的旧连接。共享范围待确认时保留各端原有的连接。
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			if r.Kind != "mcp" || r.Pending != nil || p.Pending != nil || p.Removing != nil {
				continue
			}
			for _, c := range clients {
				k := key(r.ID, c)
				if st.Written[k].Binding == "" || st.Failures[k] != "" {
					continue
				}
				if e := s.attempt(st, p.ID, r, c, false); e == nil {
					continue
				}
				if err = s.persist(st); err != nil {
					return err
				}
			}
		}
	}
	s.bind(st)
	return nil
}
func (s *Service) oauthState(data payload) (state string, checking bool) {
	srv := data.effectiveServer()
	if srv == nil || srv.AuthType == m.AuthTypeNone {
		return "", false
	}
	if s.agg != nil {
		switch s.agg.SharedStatus(srv.ID, "") {
		case "needs_auth":
			return "needs_auth", false
		case "reload", "connected", "effective":
			data.OAuthDetected = false
		case "pending", "connecting":
			checking = srv.AuthType == m.AuthTypeAuto
		}
	}
	if s.OAuth != nil && s.OAuth.HasCredential(srv.ID) {
		return "authorized", checking
	}
	if srv.AuthType == m.AuthTypeAuto && !data.OAuthDetected {
		return "", checking
	}
	return "needs_auth", checking
}

func (s *Service) view(st *library, focus string, notes []string) Catalog {
	checks := newStatusChecks()
	for i := range st.Plugins {
		p := &st.Plugins[i]
		for j, r := range p.Resources {
			data := st.Data[r.ID]
			state, checking := s.oauthState(data)
			r.OAuthState = state
			if p.Removing == nil && p.Pending == nil && r.Pending == nil {
				if r.Origin == "source" {
					r.OAuthClient = clientInfo(data.effectiveServer())
					r.Customized = data.Override != nil || data.OAuthOverride != nil
					if data.Server != nil {
						r.Endpoint = endpointHint(data)
					}
				}
				if checking && p.Enabled && r.Selected && !st.collides(r) {
					r.CheckingServer = data.Server.ID
				}
			}
			r.Status = map[string]string{}
			r.Issues = map[string]string{}
			for _, c := range clients {
				r.Status[c] = s.status(st, p, r, c, checks)
				k := key(r.ID, c)
				set(&r.Written, c, st.Written[k].ID != "")
				r.Issues[c] = st.Failures[k]
				// 旧服务由 SQLite 控制，停用失败时没有客户端文件回执可供提示。
				if r.LegacyID != 0 && !p.enabledFor(r, c) {
					if srv, ok := st.legacyServer(r); ok && srv.Enabled {
						r.Issues[c] = "stillEnabled"
					}
				}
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

// 按客户端和资源分别保存回执，便于单独重试失败项。
func (s *Service) deliver(st *library, plugin string, r Resource, c string, want bool) error {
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
			next.Server = st.Data[r.ID].effectiveServer()
			st.Written[k] = next
		} else {
			delete(st.Written, k)
		}
		if st.batch != nil && r.Kind == "skill" {
			return nil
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
		if want || prev.Binding == "" {
			return proxy.ErrEntryConflict
		}
		return s.entry(r, c, next.Binding).Commit(prev.Digest, want, save)
	}
	return s.deliverLink(plugin, r, c, want, prev, save)
}

func (s *Service) deliverLink(plugin string, r Resource, c string, want bool, prev receipt, save func(string) error) (err error) {
	store := s.shared()
	target, err := store.Path(plugin, r.Name)
	if err != nil {
		return err
	}
	cur, err := s.inspect(plugin, r, c)
	if err != nil {
		return err
	}
	if cur != "" && cur != prev.Digest {
		return proxy.ErrEntryConflict
	}
	if want {
		if err = store.Check(plugin, r.Name); err != nil {
			return err
		}
		if cur == linkReceipt(r.ID) {
			return nil
		}
	}
	path, err := store.ClientPath(c, r.Name, want)
	if err != nil {
		return err
	}
	var tx skills.SkillTransaction
	defer tx.Finish(&err)
	if want {
		if err = tx.Link(path, target); err != nil {
			if os.IsExist(err) {
				return proxy.ErrEntryConflict
			}
			return err
		}
	} else if cur != "" {
		if err = tx.Unlink(path, target); err != nil {
			return err
		}
	}
	return save(linkReceipt(r.ID))
}

func (s *Service) attempt(st *library, plugin string, r Resource, c string, want bool) error {
	k := key(r.ID, c)
	delete(st.Failures, k)
	err := s.deliver(st, plugin, r, c, want)
	if err != nil {
		reason := "ioError"
		if errors.Is(err, proxy.ErrEntryConflict) {
			reason = "conflict"
		} else if errors.Is(err, os.ErrPermission) {
			reason = "permission"
		} else if errors.Is(err, skills.ErrInvalidSnapshot) {
			reason = "invalid_skill_snapshot"
		}
		st.Failures[k] = reason
	}
	return err
}

func deliveryNotice(client, name string, err error) string {
	reason := "failed"
	if errors.Is(err, proxy.ErrEntryConflict) {
		reason = "conflict"
	} else if errors.Is(err, skills.ErrInvalidSnapshot) {
		reason = "invalid_skill_snapshot"
	}
	return fmt.Sprintf("%s/%s · %s", client, name, reason)
}

func (s *Service) commit(st *library, p *Plugin, onlyID, client string) (Catalog, error) {
	st.checkGatewayNames(p, onlyID)
	if err := s.persist(st); err != nil {
		return Catalog{}, err
	}
	notes := s.deliverPlugin(st, p, onlyID, client)
	if err := s.persist(st); err != nil {
		return Catalog{}, err
	}
	s.bind(st)
	return s.view(st, p.ID, notes), nil
}

func (st *library) checkGatewayNames(p *Plugin, onlyID string) {
	// 冲突与用户选择一起保存，避免重启后替换已发布的同名服务。
	for _, r := range p.Resources {
		if r.Kind != "mcp" || onlyID != "" && r.ID != onlyID || r.Pending != nil || p.Pending != nil {
			continue
		}
		delete(st.Failures, r.ID)
		if p.Enabled && r.Selected && st.nameInUse(r.Name, r.ID) {
			st.Failures[r.ID] = "gatewayConflict"
		}
	}
}

func (s *Service) deliverPlugin(st *library, p *Plugin, onlyID, client string) []string {
	var notes []string
	for _, r := range p.Resources {
		if onlyID != "" && r.ID != onlyID {
			continue
		}
		if (p.Pending != nil || r.Pending != nil) && (p.Enabled || p.Pending != nil) {
			continue
		}
		if st.blocked(r) {
			notes = append(notes, r.Name+" · gatewayConflict")
			continue
		}
		if r.LegacyID != 0 {
			if err := s.syncLegacy(st, r, p.Enabled && r.Selected); err != nil {
				notes = append(notes, r.Name+" · failed")
			}
			continue
		}
		for _, c := range clients {
			if client != "" && client != c {
				continue
			}
			want := p.enabledFor(r, c)
			if err := s.attempt(st, p.ID, r, c, want && r.Kind == "skill"); err != nil {
				notes = append(notes, deliveryNotice(c, r.target(c), err))
			}
		}
	}
	return notes
}

func (s *Service) Switch(id, rid string, on bool) (Catalog, error) {
	if rid == "" {
		return s.SwitchPlugins(map[string]bool{id: on})
	}
	return s.change(id, rid, on, false)
}
func (s *Service) ConfirmScope(id, rid string, on bool) (Catalog, error) {
	return s.change(id, rid, on, true)
}
func (s *Service) change(id, rid string, on, confirm bool) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	p := st.find(id)
	if p == nil {
		return Catalog{}, errors.New("invalid_target")
	}
	if p.Removing != nil {
		return Catalog{}, errors.New("unfinished")
	}
	if rid == "" {
		if (p.Pending != nil) != confirm {
			return Catalog{}, errors.New("invalid_target")
		}
		p.Enabled, p.Pending = on, nil
	} else {
		r := p.item(rid)
		if r == nil || (r.Pending != nil) != confirm {
			return Catalog{}, errors.New("invalid_target")
		}
		if p.Pending != nil || !p.Enabled && !confirm {
			return Catalog{}, errors.New("paused")
		}
		if on && p.Enabled && r.Kind == "mcp" && st.nameInUse(r.Name, r.ID) {
			return Catalog{}, errors.New("gatewayConflict")
		}
		if r.LegacyID != 0 {
			if _, ok := st.legacyServer(*r); !ok {
				return Catalog{}, errors.New("conflict")
			}
		}
		r.Selected, r.Pending = on, nil
	}
	return s.commit(st, p, rid, "")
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
	r := p.item(rid)
	if r == nil || c != "claude" && c != "codex" {
		return Catalog{}, errors.New("invalid_target")
	}
	switch s.status(st, p, *r, c, newStatusChecks()) {
	case "failed", "retry", "conflict", "needs_auth", "gatewayConflict":
	default:
		return s.view(st, id, nil), nil
	}
	if s.agg != nil {
		sid := r.LegacyID
		if srv := st.Data[rid].Server; srv != nil {
			sid = srv.ID
		}
		if sid != 0 && s.agg.SharedStatus(sid, c) == "failed" {
			s.agg.Reconnect(sid)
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
	// 未选中的客户端保留原有的受管段落，也不参与回滚。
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

// 独立网关不能接管缺少匹配回执的同名条目。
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
	err = entry.Commit(st.Gateway[client], enable, func(digest string) error {
		st.Gateway[client] = digest
		return s.persist(st)
	})
	if err == nil && s.agg != nil {
		s.agg.ResetClient(client)
	}
	return err
}

func (s *Service) GatewayStatus(c string) (bool, error) {
	return s.entry(Resource{Name: "portico"}, c, "").MatchesGateway()
}
func (s *Service) connected(c string) bool {
	ok, err := s.GatewayStatus(c)
	return err == nil && ok
}

func (st *library) blocked(r Resource) bool {
	return st.Failures[r.ID] == "gatewayConflict"
}

// 已启用的服务保留工具前缀，与创建顺序无关。
func (st *library) nameInUse(name, except string) bool {
	for _, p := range st.Plugins {
		if !p.Enabled || p.Pending != nil {
			continue
		}
		for _, r := range p.Resources {
			if r.Kind == "mcp" && r.ID != except && r.Name == name && r.Selected && r.Pending == nil && !st.blocked(r) {
				return true
			}
		}
	}
	return false
}

// 旧数据重名时优先保留已启用的 SQLite 服务，其余取当前 ID 最大的服务。
// OAuth 身份变更会重新分配 ID，因此 ID 顺序可能与创建顺序不同。
func (st *library) collides(r Resource) bool {
	if st.blocked(r) {
		return true
	}
	if r.LegacyID != 0 {
		return false
	}
	for _, srv := range st.legacy {
		if srv.Name == r.Name && srv.Enabled {
			return true
		}
	}
	for _, p := range st.Plugins {
		if p.Enabled && p.Pending == nil {
			for _, other := range p.Resources {
				if other.Kind == "mcp" && other.Name == r.Name && other.Selected && other.Pending == nil && other.ID != r.ID && other.LegacyID == 0 && !st.blocked(other) && st.Data[other.ID].Server.ID > st.Data[r.ID].Server.ID {
					return true
				}
			}
		}
	}
	return false
}

func (s *Service) syncLegacy(st *library, r Resource, want bool) error {
	srv, ok := st.legacyServer(r)
	if !ok {
		return proxy.ErrEntryConflict
	}
	for _, c := range clients {
		delete(st.Failures, key(r.ID, c))
	}
	if srv.Enabled == want {
		return nil
	}
	v := st.Data[r.ID]
	v.LegacySyncing = true
	st.Data[r.ID] = v
	if err := s.persist(st); err != nil {
		v.LegacySyncing = false
		st.Data[r.ID] = v
		return err
	}
	ctx := context.Background()
	err := s.Legacy.SetEnabled(ctx, srv.ID, want)
	if err != nil {
		v.LegacySyncing = false
		st.Data[r.ID] = v
	} else {
		var list []m.McpServer
		list, err = s.Legacy.List(ctx)
		if err == nil {
			err = errors.New("ioError")
			for _, actual := range list {
				if actual.ID == srv.ID && actual.Fingerprint() == srv.Fingerprint() && actual.Enabled == want {
					st.legacy[srv.ID] = actual
					v.LegacySyncing = false
					v.LegacyEnabled = want
					st.Data[r.ID] = v
					return s.persist(st)
				}
			}
		}
	}
	for _, c := range clients {
		st.Failures[key(r.ID, c)] = "ioError"
	}
	return err
}
