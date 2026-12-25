package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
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
	Token  string `json:"token"`
	Plugin Plugin `json:"plugin"`
	Update bool   `json:"update"`
}
type publication struct {
	Source              d.Input
	Name, Version, Kind string
	Items               map[string]payload
	Titles              map[string]string
}
type plan struct {
	input      Import
	preview    Preview
	hash, base string
}

func hash(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (pub *publication) put(kind, name, title string, v payload) error {
	k := kind + "/" + name
	if prev, ok := pub.Items[k]; ok && prev.digest() != v.digest() {
		return errors.New("duplicate_resource")
	}
	v.Baseline = v.digest()
	pub.Items[k] = v
	pub.Titles[k] = title
	return nil
}

// 预览不携带参数、用户信息、路径查询参数或请求头。
func endpointHint(data payload) string {
	v := data.Server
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
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return errors.New("invalid_servers")
	}
	inner, wrapped := obj["mcpServers"]
	if !wrapped {
		inner, wrapped = obj["mcp_servers"]
	}
	if wrapped {
		obj = nil
		if json.Unmarshal(inner, &obj) != nil {
			return errors.New("invalid_servers")
		}
	}
	for name, b := range obj {
		var server m.McpServer
		if json.Unmarshal(b, &server) != nil {
			return errors.New("invalid_server")
		}
		var codex struct {
			Headers map[string]string `json:"http_headers"`
		}
		if json.Unmarshal(b, &codex) != nil {
			return errors.New("invalid_server")
		}
		if server.Headers == nil {
			server.Headers = codex.Headers
		}
		server.Name = name
		if server.Type == "" {
			server.Type = m.ServerTypeStdio
			if server.URL != "" {
				server.Type = m.ServerTypeHTTP
			}
		}
		r, v, err := draftValue(Draft{Server: &server})
		if err != nil {
			return err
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
			if len(in.Config) > 8<<20 {
				return pub, errors.New("invalid_config")
			}
			var anyConfig any
			if yaml.Unmarshal([]byte(in.Config), &anyConfig) != nil {
				return pub, errors.New("invalid_config")
			}
			raw, err := json.Marshal(anyConfig)
			if err != nil {
				return pub, errors.New("invalid_config")
			}
			var cfg struct {
				Name         string
				MCPServers   json.RawMessage
				CodexServers json.RawMessage `json:"mcp_servers"`
				Skills       []Draft
			}
			if json.Unmarshal(raw, &cfg) != nil {
				return pub, errors.New("invalid_config")
			}
			if pub.Name == "" {
				pub.Name = cfg.Name
			}
			list = cfg.Skills
			if cfg.MCPServers == nil {
				cfg.MCPServers = cfg.CodexServers
			}
			if cfg.MCPServers != nil {
				if err = pub.servers(cfg.MCPServers); err != nil {
					return pub, err
				}
			}
		}
		for _, v := range list {
			r, data, err := draftValue(v)
			if err != nil {
				return pub, err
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
		if src.Input.Kind == "github" && src.Input.Subdir == "" {
			repo := strings.ToLower(strings.TrimSuffix(src.Input.Location, ".git"))
			// 只按已核实的完整发布仓库标记，解析逻辑与厂商无关。
			switch repo {
			case "https://github.com/figma/mcp-server-guide", "https://github.com/makenotion/claude-code-notion-plugin", "https://github.com/larksuite/cli":
				pub.Kind = "official"
			}
		}
		for name, b := range src.Bundles {
			if err = pub.put("skill", name, name, payload{Bundle: b}); err != nil {
				return pub, err
			}
		}
		for _, raw := range src.Servers {
			if err = pub.servers(raw); err != nil {
				return pub, err
			}
		}
	}
	if len(pub.Items) == 0 {
		return pub, errors.New("empty_plugin")
	}
	if pub.Name == "" {
		pub.Name = pub.Titles[slices.Sorted(maps.Keys(pub.Items))[0]]
	}
	if pub.Version == "" && pub.Kind != "custom" {
		pub.Version = hash(pub.Items)[:12]
	}
	return pub, nil
}

func (s *Service) Preview(ctx context.Context, in Import) (Preview, error) {
	s.mu.Lock()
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
	out := Preview{Token: uuid.NewString(), Plugin: Plugin{Name: pub.Name, Kind: pub.Kind, Source: pub.Source, Version: pub.Version}}
	old := map[string]Resource{}
	if pub.Kind != "custom" {
		for _, q := range st.Plugins {
			if q.ID == in.UpdateID || q.Kind != "custom" && q.Source.Location == pub.Source.Location && q.Source.Subdir == pub.Source.Subdir {
				out.Update = true
				out.Plugin.ID = q.ID
				out.Plugin.Name = q.Name
				for _, r := range q.Resources {
					old[r.Kind+"/"+r.Name] = r
				}
				break
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(pub.Items)) {
		kind, name, _ := strings.Cut(k, "/")
		data := pub.Items[k]
		r := Resource{Endpoint: endpointHint(data), ID: k, Kind: kind, Name: name, Title: pub.Titles[k], Files: slices.Sorted(maps.Keys(data.Bundle)), Status: map[string]string{}, Change: "add"}
		if prev, ok := old[k]; ok {
			delete(old, k)
			r.ID, r.Selected = prev.ID, prev.Selected
			saved := st.Data[prev.ID]
			switch {
			case prev.Origin != "source":
				r.Change = "keep"
			case saved.digest() != saved.Baseline:
				r.Change = "skip"
			case saved.Baseline == data.Baseline:
				r.Change = "same"
			default:
				r.Change = "update"
				r.Diff = fileDiff(saved.Bundle, data.Bundle)
			}
		}
		for _, c := range clients {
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
		out.Plugin.Resources = append(out.Plugin.Resources, r)
	}
	s.pending = &plan{input: in, preview: out, hash: hash(pub), base: hash(st)}
	return out, nil
}

func (s *Service) Apply(ctx context.Context, token, name string, choices map[string]d.Clients) (Catalog, error) {
	s.mu.Lock()
	plan := s.pending
	s.mu.Unlock()
	if plan == nil || plan.preview.Token != token {
		return Catalog{}, errors.New("stale")
	}
	pub, err := read(ctx, plan.input)
	if err != nil || hash(pub) != plan.hash {
		return Catalog{}, errors.New("stale")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	if plan != s.pending || plan.base != hash(st) {
		return Catalog{}, errors.New("stale")
	}
	preview := plan.preview
	p := st.find(preview.Plugin.ID)
	if !preview.Update {
		p = &Plugin{ID: uuid.NewString(), Kind: pub.Kind, Source: pub.Source}
		if name == "" {
			name = pub.Name
		}
		if err = st.rename(p, name); err != nil {
			return Catalog{}, err
		}
		st.Plugins = append(st.Plugins, *p)
		p = st.find(p.ID)
	}
	p.Version, p.Source, p.Kind = pub.Version, pub.Source, pub.Kind
	changed := map[string]bool{}
	var notes []string
	for _, r := range preview.Plugin.Resources {
		data := pub.Items[r.Kind+"/"+r.Name]
		action := r.Change
		r.Diff = nil
		r.Change = ""
		r.Status = nil
		switch action {
		case "add":
			r.Origin = "source"
			if pub.Kind == "custom" {
				r.Origin = "custom"
			}
			if !preview.Update {
				r.Selected = choices[r.ID]
			}
			for _, c := range clients {
				if r.Selected.Has(c) {
					set(&p.Enabled, c, true)
				}
			}
			changed[st.add(p, r, data)] = true
		case "update":
			if data.Server != nil {
				data.Server.ID = st.Data[r.ID].Server.ID
			}
			st.Data[r.ID] = data
			p.item(r.ID).Files = r.Files
			p.item(r.ID).Endpoint = r.Endpoint
			changed[r.ID] = true
		case "keep", "skip":
			notes = append(notes, r.Name+" · "+action)
		}
	}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	s.pending = nil
	for _, r := range p.Resources {
		if !changed[r.ID] {
			continue
		}
		for _, c := range clients {
			if !p.Enabled.Has(c) || !r.Selected.Has(c) {
				continue
			}
			if err = s.deliver(st, r, c, true); err != nil {
				notes = append(notes, deliveryNotice(c, r.Name, err))
			}
		}
	}
	s.bind(st)
	notes = append(notes, fmt.Sprintf("%d · applied", len(changed)))
	return s.view(st, p.ID, notes), nil
}
