package plugins

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	d "portico/internal/skills/domain"
)

type Document struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
	Body        string `json:"body" yaml:"-"`
	Raw         string `json:"raw" yaml:"-"`
}

func splitDocument(raw string) (string, string, bool) {
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n")
	head, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n")+"\n", "\n---\n")
	return head, body, ok && strings.HasPrefix(text, "---\n")
}

func parseDoc(raw string) (Document, error) {
	var doc Document
	head, body, ok := splitDocument(raw)
	if !ok || len(head) > 16384 || len(raw) > 1<<20 {
		return Document{}, errors.New("invalid_skill · SKILL.md:1")
	}
	if e := yaml.Unmarshal([]byte(head), &doc); e != nil {
		// YAML 解析错误可能包含原文，只向界面返回错误位置。
		if pos := regexp.MustCompile(`\[(\d+):(\d+)\]`).FindStringSubmatch(e.Error()); pos != nil {
			line, _ := strconv.Atoi(pos[1])
			return Document{}, fmt.Errorf("invalid_skill · SKILL.md:%d:%s", line+1, pos[2])
		}
		return Document{}, errors.New("invalid_skill · SKILL.md:2")
	}
	if !d.ValidName(doc.Name) {
		return Document{}, errors.New("invalid_skill · SKILL.md:name")
	}
	if strings.TrimSpace(doc.Description) == "" {
		return Document{}, errors.New("invalid_skill · SKILL.md:description")
	}
	doc.Raw = raw
	doc.Body = strings.TrimSuffix(body, "\n")
	return doc, nil
}

// Convert 局部更新 YAML，避免重新序列化时丢失表单未识别的字段。
func Convert(v Document, fromRaw bool) (Document, error) {
	if fromRaw {
		return parseDoc(v.Raw)
	}
	if !d.ValidName(v.Name) || strings.TrimSpace(v.Description) == "" {
		return Document{}, errors.New("invalid_skill")
	}
	quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	head := "name: " + quote(v.Name) + "\ndescription: " + quote(v.Description)
	if v.Raw != "" {
		prev, err := parseDoc(v.Raw)
		if err != nil {
			return Document{}, err
		}
		if v.Name == prev.Name && v.Description == prev.Description && v.Body == prev.Body {
			return prev, nil
		}
		head, _, _ = splitDocument(v.Raw)
		lines := strings.Split(head, "\n")
		for field, value := range map[string]string{"name": v.Name, "description": v.Description} {
			if field == "name" && prev.Name == value || field == "description" && prev.Description == value {
				continue
			}
			for i, line := range lines {
				if !strings.HasPrefix(line, field+":") {
					continue
				}
				j := i + 1
				for j < len(lines) && strings.HasPrefix(lines[j], " ") {
					j++
				}
				lines = slices.Replace(lines, i, j, field+": "+quote(value))
				break
			}
		}
		head = strings.Join(lines, "\n")
	}
	doc, err := parseDoc("---\n" + head + "\n---\n" + v.Body)
	if err != nil || doc.Name != v.Name || doc.Description != v.Description {
		return Document{}, errors.New("edit_source")
	}
	return doc, nil
}

func draftValue(v Draft) (Resource, payload, error) {
	r := Resource{Title: strings.TrimSpace(v.Title), Selected: v.Selected, Kind: "skill", Origin: "custom"}
	var data payload
	if v.Server != nil {
		srv := *v.Server
		srv.Normalize()
		if srv.Validate() != nil || strings.EqualFold(srv.Name, "portico") {
			return r, data, errors.New("invalid_server")
		}
		srv.ID = 0
		srv.Enabled = true
		r.Kind, r.Name, data.Server = "mcp", srv.Name, &srv
	} else {
		doc, err := parseDoc(v.Source)
		if err != nil || strings.TrimSpace(doc.Body) == "" {
			return r, data, errors.New("invalid_skill")
		}
		r.Name = doc.Name
		data.Bundle = d.Bundle{"SKILL.md": {Data: []byte(v.Source)}}
		size := len(v.Source)
		for path, raw := range v.Assets {
			bytes, err := base64.StdEncoding.DecodeString(raw)
			size += len(bytes)
			if err != nil || size > 32<<20 || len(v.Assets) > 2999 || !fs.ValidPath(path) || !filepath.IsLocal(path) || path == "." || strings.ContainsAny(path, "\\:") || strings.EqualFold(path, "SKILL.md") || slices.Contains(strings.Split(strings.ToLower(path), "/"), ".git") {
				return r, data, errors.New("invalid_asset")
			}
			for prev := range data.Bundle {
				if strings.HasPrefix(prev, path+"/") || strings.HasPrefix(path, prev+"/") {
					return r, data, errors.New("invalid_asset")
				}
			}
			data.Bundle[path] = d.File{Data: bytes, Executable: slices.Contains(v.Executable, path)}
		}
		r.Files = slices.Sorted(maps.Keys(data.Bundle))
	}
	r.Endpoint = endpointHint(data)
	if r.Title == "" {
		r.Title = r.Name
	}
	return r, data, nil
}
func (s *Service) Draft(id, rid string) (Draft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Draft{}, err
	}
	r := st.find(id).item(rid)
	if r == nil || r.Origin == "source" && r.Kind != "skill" {
		return Draft{}, errors.New("protected")
	}
	data := st.Data[rid]
	if r.LegacyID != 0 {
		srv, ok := st.legacyServer(*r)
		if !ok {
			return Draft{}, errors.New("conflict")
		}
		data.Server = &srv
	}
	v := Draft{ResourceID: rid, Title: r.Title, Selected: r.Selected, Server: data.Server, Assets: map[string]string{}}
	if data.Server != nil {
		if s.OAuth != nil {
			v.Authorized = s.OAuth.HasCredential(data.Server.ID)
		}
		return v, nil
	}
	b, err := s.bundle(id, r.Name, data)
	if err != nil {
		return Draft{}, err
	}
	v.BaseDigest = b.Digest()
	for path, f := range b {
		if path == "SKILL.md" {
			if !utf8.Valid(f.Data) {
				return Draft{}, errors.New("invalid_skill")
			}
			v.Source = string(f.Data)
			continue
		}
		v.Assets[path] = base64.StdEncoding.EncodeToString(f.Data)
		if f.Executable {
			v.Executable = append(v.Executable, path)
		}
	}
	return v, nil
}
func (st *library) add(p *Plugin, r Resource, v payload) string {
	r.ID = uuid.NewString()
	if v.Server != nil {
		st.Next--
		v.Server.ID = st.Next
	}
	st.Data[r.ID] = v
	p.Resources = append(p.Resources, r)
	return r.ID
}
func (s *Service) Save(id, name string, v Draft) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	r, data, err := draftValue(v)
	if err != nil {
		return Catalog{}, err
	}
	p := st.find(id)
	if p != nil && p.Removing != nil {
		return Catalog{}, errors.New("unfinished")
	}
	if id == "" {
		p, err = st.createPlugin(name, Plugin{Name: r.Title, Kind: "custom"})
		if err != nil {
			return Catalog{}, err
		}
	}
	if p == nil || p.Kind != "custom" && r.Kind != "skill" {
		return Catalog{}, errors.New("protected")
	}
	for _, item := range p.Resources {
		if item.ID != v.ResourceID && item.Kind == r.Kind && strings.EqualFold(item.Name, r.Name) {
			return Catalog{}, errors.New("duplicate_resource")
		}
	}
	if p.Kind != "custom" {
		r.Origin = "personal"
	}
	if id == "" {
		p.Enabled = r.Selected
	} else if !p.Enabled || p.Pending != nil {
		r.Selected = false
	}
	if r.Kind == "mcp" && r.Selected && st.nameInUse(r.Name, v.ResourceID) {
		return Catalog{}, errors.New("gatewayConflict")
	}
	var retired int64
	if v.ResourceID != "" {
		prev := p.item(v.ResourceID)
		if !st.canEdit(prev, r) {
			return Catalog{}, errors.New("protected")
		}
		if !p.Enabled || p.Pending != nil || prev.Pending != nil {
			r.Selected = prev.Selected
		}
		r.Pending = prev.Pending
		r.Aliases = prev.Aliases
		if prev.LegacyID != 0 {
			return s.editLegacy(st, p, prev, r, data, v.AuthRef)
		}
		r.ID = prev.ID
		if r.Kind == "skill" {
			prior := st.Data[r.ID]
			r.Origin = prev.Origin
			data.Baseline = prior.Baseline
			data.BundleDigest = prior.BundleDigest
			if v.BaseDigest != "" {
				data.BundleDigest = v.BaseDigest
			}
			if prev.Name != r.Name {
				st.removeSkill(p.ID, prev.Name, data.BundleDigest)
				data.BundleDigest = ""
			}
			for _, c := range clients {
				if !p.enabledFor(*prev, c) && st.Written[key(r.ID, c)].ID != "" {
					return Catalog{}, errors.New("unfinished")
				}
			}
		}
		if data.Server != nil {
			old := st.Data[r.ID].Server
			data.Server.ID = old.ID
			if v.AuthRef != "" || !old.OAuthIdentityEquals(*data.Server) {
				retired = old.ID
				st.Next--
				data.Server.ID = st.Next
			}
		}
		*prev = r
		st.Data[r.ID] = data
	} else {
		r.ID = st.add(p, r, data)
	}
	if v.AuthRef != "" {
		if s.OAuth == nil || data.Server == nil {
			return Catalog{}, errors.New("needs_auth")
		}
		if err = s.OAuth.CommitDraft(v.AuthRef, *data.Server); err != nil {
			return Catalog{}, err
		}
	}
	var cat Catalog
	if !p.Enabled || p.Pending != nil || r.Pending != nil {
		// 暂停或待确认时保存编辑但不分发，撤回失败需由用户单独重试。
		if err = s.persist(st); err == nil {
			cat = s.view(st, p.ID, nil)
		}
	} else {
		cat, err = s.commit(st, p, r.ID, "")
	}
	if s.OAuth != nil {
		if err != nil && v.AuthRef != "" {
			_ = s.OAuth.Clear(context.Background(), data.Server.ID)
		}
		if err == nil && v.AuthRef != "" {
			s.OAuth.CancelDraft(v.AuthRef)
		}
		if err == nil && retired != 0 {
			_ = s.OAuth.Clear(context.Background(), retired)
		}
	}
	return cat, err
}
func (s *Service) Rename(id, name string) (Catalog, error) {
	return s.editPlugin(id, func(st *library, p *Plugin) error {
		if p.Kind != "custom" {
			return errors.New("invalid_target")
		}
		return st.rename(p, name)
	})
}

func (s *Service) SetArchived(id string, archived bool) (Catalog, error) {
	return s.editPlugin(id, func(_ *library, p *Plugin) error {
		p.Archived = archived
		return nil
	})
}

func (s *Service) editPlugin(id string, edit func(*library, *Plugin) error) (Catalog, error) {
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
	if err = edit(st, p); err != nil {
		return Catalog{}, err
	}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	return s.view(st, id, nil), nil
}

func (s *Service) Inspect(id, rid string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return "", err
	}
	r := st.find(id).item(rid)
	if r == nil {
		return "", errors.New("invalid_target")
	}
	v := st.Data[rid]
	if r.LegacyID != 0 {
		return r.Endpoint, nil
	}
	if v.Server != nil {
		return endpointHint(v), nil
	}
	b, err := s.bundle(id, r.Name, v)
	if err != nil {
		return "", err
	}
	return string(b["SKILL.md"].Data), nil
}

func (s *Service) CheckDraft(id string, v Draft) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return nil, err
	}
	r, _, err := draftValue(v)
	if err != nil {
		return nil, err
	}
	p := st.find(id)
	if p != nil && p.Removing != nil {
		return nil, errors.New("unfinished")
	}
	if v.ResourceID != "" {
		old := p.item(v.ResourceID)
		if !st.canEdit(old, r) {
			return nil, errors.New("protected")
		}
		r.ID, r.Aliases = old.ID, old.Aliases
	}
	out := map[string]string{}
	for _, c := range clients {
		switch {
		case !r.Selected:
			out[c] = "off"
		case p != nil && (!p.Enabled || p.Pending != nil):
			out[c] = "paused"
		case r.Kind == "mcp" && st.nameInUse(r.Name, r.ID):
			out[c] = "gatewayConflict"
		case r.Kind == "mcp" && !s.connected(c):
			out[c] = "disconnected"
		case r.Kind == "mcp":
			// 共享服务只占用网关命名空间，同名的外部连接不受影响。
			continue
		default:
			cur, e := s.inspect(id, r, c)
			if e != nil {
				out[c] = "failed"
			} else if cur != "" && cur != st.Written[key(r.ID, c)].Digest {
				out[c] = "conflict"
			}
		}
	}
	return out, nil
}

func (st *library) canEdit(prev *Resource, next Resource) bool {
	if prev == nil || prev.Kind != next.Kind {
		return false
	}
	if prev.Origin == "source" {
		return next.Kind == "skill" && next.Name == prev.Name
	}
	if prev.Name == next.Name {
		return true
	}
	return next.Kind == "skill" && st.Written[key(prev.ID, "claude")].ID == "" && st.Written[key(prev.ID, "codex")].ID == ""
}
