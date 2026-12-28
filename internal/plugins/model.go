// Package plugins 管理资源归属与用户选择。客户端回执与用户意图分开保存。
package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

var clients = []string{"claude", "codex"}

type Resource struct {
	Aliases  map[string]string `json:"aliases"`
	Issues   map[string]string `json:"issues"`
	Written  d.Clients         `json:"written"`
	ID       string            `json:"id"`
	Kind     string            `json:"kind"`
	Name     string            `json:"name"`
	Title    string            `json:"title"`
	Origin   string            `json:"origin"`
	Selected d.Clients         `json:"selected"`
	Files    []string          `json:"files"`
	Status   map[string]string `json:"status"`
	Diff     []string          `json:"diff"`
	Endpoint string            `json:"endpoint"`
	Change   string            `json:"change"`
}
type Removal struct {
	ResourceID string   `json:"resourceId"`
	LocalName  string   `json:"localName"`
	Skipped    []string `json:"skipped"`
}
type Plugin struct {
	Removing  *Removal   `json:"removing,omitempty"`
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Source    d.Input    `json:"source"`
	Version   string     `json:"version"`
	Enabled   d.Clients  `json:"enabled"`
	Resources []Resource `json:"resources"`
}
type Existing struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Client string `json:"client"`
}
type Catalog struct {
	Existing     []Existing        `json:"existing"`
	Sections     map[string]string `json:"sections"`
	Plugins      []Plugin          `json:"plugins"`
	Instructions d.Instructions    `json:"instructions"`
	Notices      []string          `json:"notices"`
	Focus        string            `json:"focus"`
}
type Draft struct {
	Authorized bool              `json:"authorized"`
	AuthRef    string            `json:"authRef"`
	ResourceID string            `json:"resourceId"`
	Title      string            `json:"title"`
	Clients    d.Clients         `json:"clients"`
	Server     *m.McpServer      `json:"server,omitempty"`
	Source     string            `json:"source"`
	Assets     map[string]string `json:"assets"` // base64
	Executable []string          `json:"executable"`
}
type payload struct {
	Files    map[string]string
	Server   *m.McpServer
	Bundle   d.Bundle
	Baseline string
}

func (v payload) digest() string {
	if v.Server != nil {
		return v.Server.Fingerprint()
	}
	return v.Bundle.Digest()
}

type receipt struct {
	Files                    map[string]string
	Server                   *m.McpServer
	ID, Key, Digest, Binding string
}
type library struct {
	Sections     map[string]string
	Failures     map[string]string
	Schema       int
	Next         int64
	Plugins      []Plugin
	Data         map[string]payload
	Written      map[string]receipt
	Gateway      map[string]string
	Instructions d.Instructions
}
type Service struct {
	OAuth          *gateway.OAuthManager
	mu             sync.Mutex
	home, endpoint string
	agg            *gateway.Aggregator
	pending        *plan
}

func New(home, endpoint string, agg *gateway.Aggregator) *Service {
	return &Service{home: home, endpoint: endpoint, agg: agg}
}
func (s *Service) path() string { return filepath.Join(s.home, ".portico", "plugins.json") }
func (s *Service) persist(st *library) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(s.path()), 0700); err != nil {
		return err
	}
	return storage.AtomicWriteFile(s.path(), data, 0600)
}

func (st *library) find(id string) *Plugin {
	for i := range st.Plugins {
		if st.Plugins[i].ID == id {
			return &st.Plugins[i]
		}
	}
	return nil
}
func (p *Plugin) item(id string) *Resource {
	if p != nil {
		for i := range p.Resources {
			if p.Resources[i].ID == id {
				return &p.Resources[i]
			}
		}
	}
	return nil
}
func (st *library) rename(p *Plugin, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("empty_name")
	}
	for _, q := range st.Plugins {
		if q.ID != p.ID && strings.EqualFold(q.Name, name) {
			return errors.New("duplicate_name")
		}
	}
	p.Name = name
	return nil
}
func set(v *d.Clients, c string, on bool) {
	if c == "claude" {
		v.Claude = on
	} else {
		v.Codex = on
	}
}
func (p *Plugin) any(c string) bool {
	for _, r := range p.Resources {
		if r.Selected.Has(c) {
			return true
		}
	}
	return false
}
func (p *Plugin) selectItem(r *Resource, c string, on bool) {
	set(&r.Selected, c, on)
	if on || !p.any(c) {
		set(&p.Enabled, c, on)
	}
}
func key(id, c string) string { return id + "/" + c }

// 只在新目录不存在时迁移。旧库留作恢复依据，临时文件不会参与下次启动。
// 兼容 v1。仅补齐内存中的新增字段，直到用户提交才写回。
func (st *library) defaults() {
	if st.Failures == nil {
		st.Failures = map[string]string{}
	}
	if st.Sections == nil {
		st.Sections = map[string]string{}
		for _, c := range clients {
			if st.Instructions.Clients.Has(c) {
				st.Sections[c] = st.Instructions.Text
			}
		}
	}
}
func (s *Service) load() (*library, error) {
	var st library
	data, err := os.ReadFile(s.path())
	if err == nil {
		if json.Unmarshal(data, &st) != nil || st.Schema != 1 || st.Data == nil || st.Written == nil {
			return nil, errors.New("invalid_catalog")
		}
		st.defaults()
		return &st, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	old, err := (skills.Store{Home: s.home}).Load()
	if err != nil {
		return nil, err
	}
	st = library{Schema: 1, Plugins: []Plugin{}, Instructions: old.Instructions, Data: map[string]payload{}, Written: map[string]receipt{}}
	st.defaults()
	claimed := map[string]bool{}
	for _, src := range old.Sources {
		if len(src.Skills) == 0 {
			continue
		}
		p := Plugin{ID: uuid.NewString(), Kind: "custom"}
		name := src.Location
		origin := "custom"
		if src.Kind != "manual" {
			p.Kind, origin = "third", "source"
			p.Source = d.Input{Kind: src.Kind, Location: src.Location, Branch: src.Branch, Subdir: src.Subdir}
			p.Version = src.Revision
			name = src.Skills[0].Plugin
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(src.Location), ".git")
			}
		}
		if strings.TrimSpace(name) == "" {
			name = src.Skills[0].Name
		}
		for n := 2; st.rename(&p, name) != nil; n++ {
			name = fmt.Sprintf("%s (%d)", src.Skills[0].Name, n)
		}
		for _, sk := range src.Skills {
			b := old.Bundles[sk.Digest]
			if b == nil || b.Digest() != sk.Digest {
				return nil, errors.New("invalid_skill_snapshot")
			}
			r := Resource{ID: uuid.NewString(), Kind: "skill", Name: sk.Name, Title: sk.Title, Origin: origin, Files: sk.Files, Selected: sk.Clients}
			if r.Title == "" {
				r.Title = r.Name
			}
			st.Data[r.ID] = payload{Bundle: b, Baseline: sk.Digest}
			for _, c := range clients {
				dest := c + "/" + sk.Name
				if !r.Selected.Has(c) {
					continue
				}
				set(&p.Enabled, c, true)
				if v := old.Installed[dest]; v != "" && !claimed[dest] {
					st.Written[key(r.ID, c)] = receipt{ID: r.ID, Key: dest, Digest: v}
					claimed[dest] = true
				}
			}
			p.Resources = append(p.Resources, r)
		}
		st.Plugins = append(st.Plugins, p)
	}
	if len(old.Sources) == 0 && old.Instructions.Text == "" {
		return &st, nil
	}
	return &st, s.persist(&st)
}
