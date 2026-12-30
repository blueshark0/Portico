package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

type Import struct {
	Source   d.Input `json:"source"`
	Config   string  `json:"config"`
	Name     string  `json:"name"`
	Items    []Draft `json:"items"`
	UpdateID string  `json:"updateId"`
}
type Preview struct {
	ServerChoices []ServerChoice `json:"serverChoices,omitempty"`
	Token         string         `json:"token"`
	Plugin        Plugin         `json:"plugin"`
	Update        bool           `json:"update"`
}
type publication struct {
	Variants            map[string]map[string]payload `json:",omitempty"`
	Source              d.Input
	Name, Version, Kind string
	Items               map[string]payload
	Titles              map[string]string
}
type plan struct {
	unresolved          *publication
	choiceToken         string
	selected            map[string]string
	oauth               map[string]Draft
	input               Import
	preview             Preview
	hash, base, targets string
}

func hash(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (pub *publication) put(kind, name, title string, v payload) error {
	k := kind + "/" + name
	if prev, ok := pub.Items[k]; ok && prev.digest() != v.digest() {
		return errors.New("duplicate_resource")
	}
	v.Baseline = v.digest()
	v.Files = fingerprints(v.Bundle)
	pub.Items[k] = v
	pub.Titles[k] = title
	return nil
}

// 命令参数、请求头和 URL 中的用户信息、路径或查询参数都可能包含凭据。
func endpointHint(data payload) string {
	v := data.effectiveServer()
	if v == nil {
		return ""
	}
	if v.Type == m.ServerTypeStdio {
		return "stdio · " + filepath.Base(v.Command)
	}
	u, err := url.Parse(v.URL)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func fileDiff(a, b d.Bundle) []string {
	changes := map[string]string{}
	for path, old := range a {
		if next, ok := b[path]; !ok {
			changes[path] = "− "
		} else if old.Executable != next.Executable || !bytes.Equal(old.Data, next.Data) {
			changes[path] = "~ "
		}
	}
	for path := range b {
		if _, ok := a[path]; !ok {
			changes[path] = "+ "
		}
	}
	var list []string
	for _, path := range slices.Sorted(maps.Keys(changes)) {
		list = append(list, changes[path]+path)
	}
	return list
}

func (pub *publication) servers(raw []byte) error {
	// 仓库中的 .mcp.json 不经过配置文件解析，先检查重复键再读取原始 JSON。
	var checked any
	if yaml.Unmarshal(raw, &checked) != nil {
		return errors.New("invalid_servers · mcpServers")
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return errors.New("invalid_servers")
	}
	inner, wrapped := obj["mcpServers"]
	if wrapped && obj["mcp_servers"] != nil {
		return errors.New("duplicate_resource · mcpServers")
	}
	if !wrapped {
		inner, wrapped = obj["mcp_servers"]
	}
	if wrapped {
		obj = nil
		if json.Unmarshal(inner, &obj) != nil || obj == nil {
			return errors.New("invalid_servers")
		}
	}
	for name, b := range obj {
		var server m.McpServer
		if json.Unmarshal(b, &server) != nil {
			return errors.New("invalid_server")
		}
		var options struct {
			AuthType *m.AuthType       `json:"authType"`
			Headers  map[string]string `json:"http_headers"`
		}
		if json.Unmarshal(b, &options) != nil {
			return errors.New("invalid_server")
		}
		if server.Headers == nil {
			server.Headers = options.Headers
		}
		server.Name = name
		if server.Type == "" {
			server.Type = m.ServerTypeStdio
			if server.URL != "" {
				server.Type = m.ServerTypeHTTP
			}
		}
		// 旧配置中若有 URL 凭据、静态 Authorization 或非回环明文 HTTP，则跳过 OAuth 自动检测。
		if options.AuthType == nil && server.Type == m.ServerTypeHTTP {
			server.AuthType = m.AuthTypeAuto
			if server.Validate() != nil {
				server.AuthType = m.AuthTypeNone
			}
		}
		r, v, err := draftValue(Draft{Server: &server})
		if err != nil {
			if len(name) > 32 || !d.ValidName(name) {
				return errors.New("invalid_server · mcpServers")
			}
			return errors.New("invalid_server · mcpServers." + name)
		}
		if err = pub.put("mcp", r.Name, r.Title, v); err != nil {
			return err
		}
	}
	return nil
}
func read(ctx context.Context, in Import) (publication, error) {
	pub := publication{Kind: "third", Items: map[string]payload{}, Titles: map[string]string{}}
	switch in.Source.Kind {
	case "manual", "config":
		pub.Kind = "custom"
		pub.Name = in.Name
		list := in.Items
		if in.Source.Kind == "config" {
			var err error
			list, err = pub.config(in)
			if err != nil {
				return pub, err
			}
		}
		for _, v := range list {
			r, data, err := draftValue(v)
			if err != nil {
				return pub, err
			}
			if _, ok := pub.Items[r.Kind+"/"+r.Name]; ok {
				return pub, errors.New("duplicate_resource")
			}
			if err = pub.put(r.Kind, r.Name, r.Title, data); err != nil {
				return pub, err
			}
		}
	default:
		src, err := skills.ReadPlugin(ctx, in.Source)
		if err != nil {
			return pub, errors.New("read_source")
		}
		pub.Source, pub.Name, pub.Version = src.Input, src.Name, src.Version
		if src.Revision != "" {
			pub.Version = strings.TrimSpace(pub.Version + " " + src.Revision)
		}
		if trusted(src.Input, src.Publisher) {
			pub.Kind = "official"
		}
		for name, b := range src.Bundles {
			if err = pub.put("skill", name, name, payload{Bundle: b}); err != nil {
				return pub, err
			}
		}
		if err = pub.manifestServers(src.Servers); err != nil {
			return pub, err
		}
	}
	if len(pub.Items) == 0 {
		return pub, errors.New("empty_plugin")
	}
	if pub.Name == "" {
		pub.Name = pub.Titles[slices.Sorted(maps.Keys(pub.Items))[0]]
	}
	if pub.Version == "" && pub.Kind != "custom" {
		if len(pub.Variants) > 0 {
			pub.Version = hash(pub)[:12]
		} else {
			pub.Version = hash(pub.Items)[:12]
		}
	}
	return pub, nil
}

// 手填表单自行管理授权草稿，丢弃预览时不能一并取消。
func (s *Service) discardPreview() {
	if s.pending != nil {
		for _, draft := range s.pending.oauth {
			if draft.AuthRef != "" {
				s.OAuth.CancelDraft(draft.AuthRef)
			}
		}
		s.pending = nil
	}
}

func (s *Service) Preview(ctx context.Context, in Import) (Preview, error) {
	s.mu.Lock()
	// 新请求立即作废旧预览，防止读取失败后沿用旧令牌或较慢的旧请求覆盖新结果。
	request := &plan{}
	s.discardPreview()
	s.pending = request
	st, err := s.load()
	s.mu.Unlock()
	if err != nil {
		return Preview{}, err
	}
	if in.UpdateID != "" {
		p := st.find(in.UpdateID)
		if p == nil || p.Kind == "custom" {
			return Preview{}, errors.New("invalid_target")
		}
		in.Source = p.Source
	}
	pub, err := read(ctx, in)
	if err != nil {
		return Preview{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != request {
		return Preview{}, errors.New("stale")
	}
	return s.review(st, in, pub, nil)
}

func (s *Service) ResolveServers(token string, selected map[string]string) (Preview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	request := s.pending
	if token == "" || request == nil || request.choiceToken != token || request.unresolved == nil {
		return Preview{}, errors.New("stale")
	}
	st, err := s.load()
	if err != nil {
		return Preview{}, err
	}
	if hash(st) != request.base {
		s.discardPreview()
		return Preview{}, errors.New("stale")
	}
	if len(selected) == 0 {
		return Preview{}, errors.New("invalid_server_choice")
	}
	return s.review(st, request.input, *request.unresolved, maps.Clone(selected))
}

func (s *Service) review(st *library, in Import, pub publication, selected map[string]string) (Preview, error) {
	out := Preview{Token: uuid.NewString(), Plugin: Plugin{Name: pub.Name, Kind: pub.Kind, Source: pub.Source, Version: pub.Version}}
	oauth := map[string]Draft{}
	old := map[string]Resource{}
	if pub.Kind != "custom" {
		for _, q := range st.Plugins {
			if q.Kind != "custom" && (in.UpdateID == "" || q.ID == in.UpdateID) && sameRoot(q.Source, pub.Source) {
				if q.Removing != nil {
					return Preview{}, errors.New("unfinished")
				}
				out.Update = true
				out.Plugin.ID = q.ID
				out.Plugin.Name = q.Name
				out.Plugin.Enabled, out.Plugin.Pending = q.Enabled, q.Pending
				for _, r := range q.Resources {
					old[r.Kind+"/"+r.Name] = r
				}
				break
			}
		}
		if in.UpdateID != "" && !out.Update {
			return Preview{}, errors.New("invalid_target")
		}
	}
	if len(pub.Variants) > 0 && selected == nil {
		out.Plugin.Resources = []Resource{}
		out.ServerChoices = pub.serverChoices(st, old)
		s.pending = &plan{choiceToken: out.Token, unresolved: &pub, input: in, base: hash(st)}
		return out, nil
	}
	if err := pub.selectServers(selected); err != nil {
		return Preview{}, err
	}
	for _, k := range slices.Sorted(maps.Keys(pub.Items)) {
		kind, name, _ := strings.Cut(k, "/")
		data := pub.Items[k]
		r := Resource{Endpoint: endpointHint(data), ID: k, Kind: kind, Name: name, Title: pub.Titles[k], Files: slices.Sorted(maps.Keys(data.Bundle)), Status: map[string]string{}, Change: "add"}
		if prev, ok := old[k]; ok {
			delete(old, k)
			r.ID, r.Selected, r.Aliases, r.Pending, r.Origin = prev.ID, prev.Selected, prev.Aliases, prev.Pending, prev.Origin
			saved := st.Data[prev.ID]
			switch {
			case prev.Origin != "source":
				r = prev
				r.Status = map[string]string{}
				r.Change = "keep"
			case kind == "skill":
				b, err := s.bundle(saved)
				if err != nil {
					return Preview{}, err
				}
				saved.Bundle = b
				s.compareSkill(st, st.find(out.Plugin.ID), &r, saved, data)
			case saved.digest() != saved.Baseline:
				r.Change = "skip"
			case saved.Baseline == data.Baseline && saved.ManifestClient == data.ManifestClient:
				r.Change = "same"
			default:
				r.Change = "update"
				r.Diff = fileDiff(saved.Bundle, data.Bundle)
			}
		}
		if prev := st.Data[r.ID]; data.Server != nil && prev.Server != nil && r.Change != "skip" && r.Change != "keep" {
			data.inheritSettings(prev)
			if r.Change == "update" && prev.Override != nil {
				data.reviewOverride(prev, &r)
			}
		}
		if srv := data.effectiveServer(); srv != nil && srv.AuthType != m.AuthTypeNone &&
			in.Source.Kind != "manual" && r.Change != "skip" && r.Change != "keep" {
			if srv.AuthType == m.AuthTypeOAuth {
				r.OAuthState = "needs_auth"
			}
			if !out.Update {
				r.OAuthClient = clientInfo(srv)
				if srv.AuthType == m.AuthTypeAuto {
					r.OAuthState = "auto"
				}
				oauth[r.ID] = Draft{Server: srv}
			} else if prev := st.Data[r.ID]; prev.Server != nil {
				if prev.effectiveServer().OAuthIdentityEquals(*data.effectiveServer()) {
					r.OAuthState, _ = s.oauthState(prev)
				}
			}
		}
		for _, c := range clients {
			if kind == "mcp" && st.nameInUse(name, r.ID) {
				r.Status[c] = "gatewayConflict"
				continue
			}
			cur, e := s.inspect(r, c)
			if e != nil || cur != "" && cur != st.Written[key(r.ID, c)].Digest {
				r.Status[c] = "conflict"
			}
		}
		out.Plugin.Resources = append(out.Plugin.Resources, r)
	}
	for _, k := range slices.Sorted(maps.Keys(old)) {
		r := old[k]
		r.Change = "keep"
		if data := st.Data[r.ID]; data.Override != nil || data.OAuthOverride != nil {
			r.OverrideNotice = "overrideRemoved"
		}
		out.Plugin.Resources = append(out.Plugin.Resources, r)
	}
	// 深拷贝表单和预览，防止调用方在确认前改写操作或授权引用。
	type review struct {
		Input   Import
		Preview Preview
	}
	frozen, err := json.Marshal(review{in, out})
	if err != nil {
		return Preview{}, err
	}
	var saved review
	if err = json.Unmarshal(frozen, &saved); err != nil {
		return Preview{}, err
	}
	s.pending = &plan{selected: selected, oauth: oauth, input: saved.Input, preview: saved.Preview, hash: hash(pub), base: hash(st), targets: s.snapshot(out.Plugin)}
	return out, nil
}

func (s *Service) Apply(ctx context.Context, token, name string, choices map[string]bool) (Catalog, error) {
	s.mu.Lock()
	plan := s.pending
	s.mu.Unlock()
	if token == "" || plan == nil || plan.preview.Token != token {
		return Catalog{}, errors.New("stale")
	}
	pub, err := read(ctx, plan.input)
	if err != nil || pub.selectServers(plan.selected) != nil || hash(pub) != plan.hash {
		s.mu.Lock()
		if s.pending == plan {
			s.discardPreview()
		}
		s.mu.Unlock()
		return Catalog{}, errors.New("stale")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	if plan != s.pending || plan.base != hash(st) || plan.targets != s.snapshot(plan.preview.Plugin) {
		if s.pending == plan {
			s.discardPreview()
		}
		return Catalog{}, errors.New("stale")
	}
	preview := plan.preview
	p := st.find(preview.Plugin.ID)
	if !preview.Update {
		p, err = st.createPlugin(name, Plugin{Name: pub.Name, Kind: pub.Kind, Source: pub.Source})
		if err != nil {
			return Catalog{}, err
		}
	}
	p.Version, p.Source, p.Kind = pub.Version, pub.Source, pub.Kind
	changed := map[string]bool{}
	var notes []string
	var retired []int64
	type partialUpdate struct {
		digest  string
		changes d.Bundle
	}
	partial := map[string]partialUpdate{}
	for _, r := range preview.Plugin.Resources {
		data := pub.Items[r.Kind+"/"+r.Name]
		action := r.Change
		if hasSkipped(r.Diff) {
			for _, diff := range r.Diff {
				if strings.HasPrefix(diff, "! ") {
					notes = append(notes, r.Name+"/"+diff[2:]+" · skip")
				}
			}
		}
		if r.OverrideNotice == "overrideConfirm" && !choices[r.ID] {
			return Catalog{}, errors.New("overrideConfirm")
		}
		r.OverrideNotice = ""
		r.Diff = nil
		r.Change = ""
		if data.Server != nil && data.Server.AuthType == m.AuthTypeAuto && choices[r.ID] && r.OAuthState == "needs_auth" {
			data.OAuthDetected = true
		}
		r.OAuthState = ""
		r.OAuthClient = nil
		r.Status = nil
		switch action {
		case "add":
			if draft := plan.oauth[r.ID]; draft.Server != nil && choices[r.ID] {
				if pub.Kind == "custom" {
					srv := *draft.Server
					data.Server = &srv
				} else {
					data.setClient(draft.Server)
				}
			}
			r.Origin = "source"
			if pub.Kind == "custom" {
				r.Origin = "custom"
			}
			if !preview.Update {
				r.Selected = choices[r.ID]
				if r.Selected && r.Kind == "mcp" && st.nameInUse(r.Name, r.ID) {
					return Catalog{}, errors.New("gatewayConflict")
				}
			}
			if r.Selected {
				p.Enabled = true
			}
			changed[st.add(p, r, data)] = true
		case "update":
			if data.Server != nil {
				data.inheritSettings(st.Data[r.ID])
				old := st.Data[r.ID].effectiveServer()
				data.Server.ID = old.ID
				if !old.OAuthIdentityEquals(*data.effectiveServer()) {
					if old.AuthType != m.AuthTypeNone {
						retired = append(retired, old.ID)
					}
					st.Next--
					data.Server.ID = st.Next
				} else if data.effectiveServer().AuthType == m.AuthTypeAuto {
					data.OAuthDetected = st.Data[r.ID].OAuthDetected
				}
			} else {
				old := st.Data[r.ID]
				old.Bundle, err = s.bundle(old)
				if err != nil {
					return Catalog{}, err
				}
				var changes d.Bundle
				data, changes = s.compareSkill(st, p, &r, old, data)
				localEdits := !maps.Equal(data.Files, fingerprints(data.Bundle))
				for _, c := range clients {
					k := key(r.ID, c)
					rec, ok := st.Written[k]
					if !ok {
						continue
					}
					if rec.Files == nil && rec.Digest == old.digest() {
						rec.Files = fingerprints(old.Bundle)
						st.Written[k] = rec
					}
					if cur, e := s.inspect(r, c); e == nil && cur != "" && (cur != rec.Digest || localEdits) {
						partial[k] = partialUpdate{cur, changes}
					}
				}
			}
			st.Data[r.ID] = data
			resource := p.item(r.ID)
			resource.Files = r.Files
			resource.Endpoint = r.Endpoint
			changed[r.ID] = true
		case "keep", "skip":
			notes = append(notes, r.Name+" · "+action)
		}
	}
	var drafts []Draft
	if plan.input.Source.Kind == "manual" {
		drafts = plan.input.Items
	} else {
		for rid, draft := range plan.oauth {
			if draft.AuthRef != "" && choices[rid] {
				drafts = append(drafts, draft)
			}
		}
	}
	if err = s.persistImport(st, p, drafts); err != nil {
		return Catalog{}, err
	}
	s.discardPreview()
	if s.OAuth != nil {
		for _, sid := range retired {
			if err = s.OAuth.Clear(context.Background(), sid); err != nil {
				notes = append(notes, "OAuth · failed")
			}
		}
	}
	for _, r := range p.Resources {
		if !changed[r.ID] {
			continue
		}
		for _, c := range clients {
			if r.Kind == "mcp" || !p.enabledFor(r, c) || r.Pending != nil || p.Pending != nil {
				continue
			}
			k := key(r.ID, c)
			if update, ok := partial[k]; ok {
				err = s.partial(st, r, c, st.Written[k], update.digest, update.changes)
				if err != nil {
					notes = append(notes, deliveryNotice(c, r.Name, err))
				}
				continue
			}
			if err = s.attempt(st, r, c, true); err != nil {
				notes = append(notes, deliveryNotice(c, r.target(c), err))
			}
		}
	}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	s.bind(st)
	notes = append(notes, fmt.Sprintf("%d · applied", len(changed)))
	return s.view(st, p.ID, notes), nil
}

func repository(location string) string {
	return strings.ToLower(strings.TrimSuffix(strings.Replace(location, "git@github.com:", "https://github.com/", 1), ".git"))
}
func sameRoot(a, b d.Input) bool {
	if a.Kind == "github" && b.Kind == "github" {
		return repository(a.Location) == repository(b.Location) && a.Subdir == b.Subdir
	}
	if a.Kind == "clone" {
		a.Kind = "local"
	}
	return a.Kind == b.Kind && a.Location == b.Location && a.Subdir == b.Subdir
}

func trusted(in d.Input, publisher string) bool {
	if in.Kind != "github" || in.Subdir != "" || publisher == "" {
		return false
	}
	known := map[string]string{
		"https://github.com/chromedevtools/chrome-devtools-mcp":   "Google Chrome",
		"https://github.com/figma/mcp-server-guide":               "Figma",
		"https://github.com/makenotion/claude-code-notion-plugin": "Notion Labs",
		"https://github.com/larksuite/cli":                        "@larksuite/cli",
	}
	return known[repository(in.Location)] == publisher
}

// 前端在用户勾选服务后触发探测，地址取自当前预览。
func (s *Service) DetectPreviewOAuth(ctx context.Context, token, rid string) (bool, error) {
	s.mu.Lock()
	current := s.pending
	if token == "" || current == nil || current.preview.Token != token {
		s.mu.Unlock()
		return false, errors.New("stale")
	}
	srv := current.oauth[rid].Server
	s.mu.Unlock()
	if srv == nil || srv.AuthType != m.AuthTypeAuto || s.OAuth == nil {
		return false, errors.New("invalid_target")
	}
	required, err := s.OAuth.DetectOAuth(ctx, *srv)
	s.mu.Lock()
	defer s.mu.Unlock()
	if current != s.pending {
		return false, errors.New("stale")
	}
	if err != nil {
		safe := gateway.OAuthErrorCode(err)
		log.Printf("plugins: MCP %q OAuth 检测失败: %v", srv.Name, safe)
		return false, safe
	}
	if required {
		current.preview.Plugin.item(rid).OAuthState = "needs_auth"
	}
	return required, nil
}

// 只允许对当前预览中的新服务授权，不向前端暴露原始 URL、请求头或客户端密钥。
func (s *Service) AuthorizePreview(ctx context.Context, token, rid string) (gateway.Authorization, error) {
	s.mu.Lock()
	current := s.pending
	if token == "" || current == nil || current.preview.Token != token {
		s.mu.Unlock()
		return gateway.Authorization{}, errors.New("stale")
	}
	draft := current.oauth[rid]
	s.mu.Unlock()
	if draft.Server == nil || s.OAuth == nil {
		return gateway.Authorization{}, errors.New("invalid_target")
	}
	auth, err := s.OAuth.BeginDraft(ctx, *draft.Server)
	if err != nil {
		return gateway.Authorization{}, pluginAuthError(draft.Server.Name, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current != s.pending || current.oauth[rid].Server != draft.Server {
		s.OAuth.CancelDraft(auth.Ref)
		return gateway.Authorization{}, errors.New("stale")
	}
	if old := current.oauth[rid].AuthRef; old != "" {
		s.OAuth.CancelDraft(old)
	}
	draft.AuthRef = auth.Ref
	current.oauth[rid] = draft
	return auth, nil
}

func (s *Service) CancelAuthorization(ref string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		for rid, draft := range s.pending.oauth {
			if draft.AuthRef == ref {
				draft.AuthRef = ""
				s.pending.oauth[rid] = draft
			}
		}
	}
	s.OAuth.CancelDraft(ref)
}

// 手填和预览的临时授权均在确认时绑定到新建服务。
func (s *Service) persistImport(st *library, p *Plugin, drafts []Draft) error {
	grants := map[int64]string{}
	saved := false
	defer func() {
		for id, ref := range grants {
			if saved {
				s.OAuth.CancelDraft(ref)
			} else {
				_ = s.OAuth.Clear(context.Background(), id)
			}
		}
	}()
	for _, item := range drafts {
		if item.AuthRef == "" || item.Server == nil {
			continue
		}
		if s.OAuth == nil {
			return errors.New("needs_auth")
		}
		for _, r := range p.Resources {
			if r.Kind != "mcp" || r.Name != item.Server.Name {
				continue
			}
			a := st.Data[r.ID].effectiveServer()
			if err := s.OAuth.CommitDraft(item.AuthRef, *a); err != nil {
				return err
			}
			grants[a.ID] = item.AuthRef
		}
	}
	if err := s.persist(st); err != nil {
		return err
	}
	saved = true
	return nil
}
