package plugins

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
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

func parseDoc(raw string) (Document, error) {
	var doc Document
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n")
	head, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n")+"\n", "\n---\n")
	if !ok || !strings.HasPrefix(text, "---\n") || len(head) > 16384 || len(raw) > 1<<20 || yaml.Unmarshal([]byte(head), &doc) != nil || !d.ValidName(doc.Name) || strings.TrimSpace(doc.Description) == "" {
		return Document{}, errors.New("invalid_skill")
	}
	doc.Raw = raw
	doc.Body = strings.TrimSuffix(body, "\n")
	return doc, nil
}

// 只在表单字段真正变化时改动对应片段，未知 YAML 和正文原样保留。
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
		head, _, _ = strings.Cut(strings.TrimPrefix(strings.ReplaceAll(strings.TrimPrefix(v.Raw, "\ufeff"), "\r\n", "\n"), "---\n")+"\n", "\n---\n")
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
	r := Resource{Title: strings.TrimSpace(v.Title), Selected: v.Clients, Kind: "skill", Origin: "custom"}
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
	if r == nil || r.Origin == "source" {
		return Draft{}, errors.New("protected")
	}
	data := st.Data[rid]
	v := Draft{ResourceID: rid, Title: r.Title, Clients: r.Selected, Server: data.Server, Assets: map[string]string{}}
	for path, f := range data.Bundle {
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
	if id == "" {
		p = &Plugin{ID: uuid.NewString(), Kind: "custom"}
		if name == "" {
			name = r.Title
		}
		if err = st.rename(p, name); err != nil {
			return Catalog{}, err
		}
		st.Plugins = append(st.Plugins, *p)
		p = st.find(p.ID)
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
	var prior d.Clients
	if v.ResourceID != "" {
		prev := p.item(v.ResourceID)
		if prev == nil || prev.Origin == "source" || prev.Kind != r.Kind || prev.Name != r.Name {
			return Catalog{}, errors.New("protected")
		}
		prior = prev.Selected
		r.ID = prev.ID
		if data.Server != nil {
			data.Server.ID = st.Data[r.ID].Server.ID
		}
		*prev = r
		st.Data[r.ID] = data
	} else {
		r.ID = st.add(p, r, data)
	}
	for _, c := range clients {
		if prior.Has(c) != v.Clients.Has(c) {
			p.selectItem(p.item(r.ID), c, v.Clients.Has(c))
		}
	}
	return s.commit(st, p, r.ID, "")
}
func (s *Service) Rename(id, name string) (Catalog, error) {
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
	if err = st.rename(p, name); err != nil {
		return Catalog{}, err
	}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	return s.view(st, id, nil), nil
}
