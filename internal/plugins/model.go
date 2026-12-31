// Package plugins 管理资源归属与用户选择。客户端回执与用户意图分开保存。
package plugins

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	gateway "portico/internal/mcpgateway/application"
	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

var clients = []string{"claude", "codex"}

type Resource struct {
	Customized     bool              `json:"customized,omitempty"`
	OverrideNotice string            `json:"overrideNotice,omitempty"`
	OAuthClient    *OAuthClient      `json:"oauthClient,omitempty"`
	CheckingServer int64             `json:"checkingServer,omitempty"`
	OAuthState     string            `json:"oauthState,omitempty"`
	Aliases        map[string]string `json:"aliases"`
	Issues         map[string]string `json:"issues"`
	Written        d.Clients         `json:"written"`
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	Name           string            `json:"name"`
	Title          string            `json:"title"`
	Origin         string            `json:"origin"`
	LegacyID       int64             `json:"legacyId,omitempty"`
	Pending        *d.Clients        `json:"pending,omitempty"`
	Selected       bool              `json:"selected"`
	Files          []string          `json:"files"`
	Status         map[string]string `json:"status"`
	Diff           []string          `json:"diff"`
	Endpoint       string            `json:"endpoint"`
	Change         string            `json:"change"`
}
type Removal struct {
	ResourceID string   `json:"resourceId"`
	Skipped    []string `json:"skipped"`
}
type Plugin struct {
	Removing  *Removal   `json:"removing,omitempty"`
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Source    d.Input    `json:"source"`
	Version   string     `json:"version"`
	Pending   *d.Clients `json:"pending,omitempty"`
	Enabled   bool       `json:"enabled"`
	Archived  bool       `json:"archived,omitempty"`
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
	BaseDigest string            `json:"baseDigest,omitempty"`
	Authorized bool              `json:"authorized"`
	AuthRef    string            `json:"authRef"`
	ResourceID string            `json:"resourceId"`
	Title      string            `json:"title"`
	Selected   bool              `json:"selected"`
	Server     *m.McpServer      `json:"server,omitempty"`
	Source     string            `json:"source"`
	Assets     map[string]string `json:"assets"` // base64
	Executable []string          `json:"executable"`
}
type payload struct {
	OAuthDetected bool `json:",omitempty"` // 已在预览收到质询，不参与来源指纹
	LegacyEnabled bool `json:",omitempty"`
	LegacySyncing bool `json:",omitempty"`
	Server        *m.McpServer
	Bundle        d.Bundle `json:",omitempty"`
	BundleDigest  string   `json:",omitempty"`
	Baseline      string

	Override       *ServerOverride `json:",omitempty"`
	ManifestClient string          `json:",omitempty"`
	OAuthOverride  *oauthIdentity  `json:",omitempty"`
}

func (v payload) digest() string {
	if v.Server != nil {
		return v.Server.Fingerprint()
	}
	if v.BundleDigest != "" {
		return v.BundleDigest
	}
	return v.Bundle.Digest()
}

type receipt struct {
	Server                   *m.McpServer
	ID, Key, Digest, Binding string
}
type library struct {
	Generation    string `json:",omitempty"`
	hasState      bool
	batch         *switchBatch
	Unmanaged     map[int64]bool `json:",omitempty"`
	legacy        map[int64]m.McpServer
	original      []byte
	originalState []byte
	removed       map[skillLocation]string
	lastSaved     []byte
	Sections      map[string]string
	Failures      map[string]string
	Schema        int
	Next          int64
	Plugins       []Plugin
	Data          map[string]payload
	Written       map[string]receipt
	Gateway       map[string]string
	Instructions  d.Instructions
}
type Service struct {
	Legacy         LegacyStore
	OAuth          *gateway.OAuthManager
	mu             sync.Mutex
	home, endpoint string
	agg            *gateway.Aggregator
	pending        *plan
	cachedInfo     os.FileInfo
	cachedCatalog  []byte
}

func New(home, endpoint string, agg *gateway.Aggregator) *Service {
	return &Service{home: home, endpoint: endpoint, agg: agg}
}
func (s *Service) path() string { return filepath.Join(s.home, ".portico", "plugins.json") }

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
func (st *library) createPlugin(name string, p Plugin) (*Plugin, error) {
	p.ID = uuid.NewString()
	if name == "" {
		name = p.Name
	}
	if err := st.rename(&p, name); err != nil {
		return nil, err
	}
	st.Plugins = append(st.Plugins, p)
	return st.find(p.ID), nil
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
func key(id, c string) string { return id + "/" + c }

// 只在内存中补齐旧版插件库的缺失字段，避免读取时改写文件。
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
func (s *Service) readCatalog() (*library, error) {
	var st library
	data, err := s.catalogBytes()
	if err == nil {
		if decodeCatalog(data, &st) != nil || st.Data == nil || st.Written == nil || !s.validReceipts(&st) {
			return nil, errors.New("invalid_catalog")
		}
		if st.Schema < catalogSchema {
			st.original = data
		}
		if st.Schema >= 4 {
			st.lastSaved = data
			if err = s.readSwitchState(&st); err != nil {
				return nil, err
			}
		}
		st.defaults()
		return &st, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	// 仅在插件库文件缺失时迁移，忽略临时文件并保留旧技能库以便恢复。
	old, err := (skills.Store{Home: s.home}).Load()
	if err != nil {
		return nil, err
	}
	st = library{Schema: 2, Plugins: []Plugin{}, Instructions: old.Instructions, Data: map[string]payload{}, Written: map[string]receipt{}}
	st.defaults()
	claimed := map[string]string{}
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
			if !d.ValidName(sk.Name) || b == nil || b.Digest() != sk.Digest {
				return nil, errors.New("invalid_skill_snapshot")
			}
			r := Resource{ID: uuid.NewString(), Kind: "skill", Name: sk.Name, Title: sk.Title, Origin: origin, Files: sk.Files, Selected: sk.Clients.Claude && sk.Clients.Codex}
			if sk.Clients.Claude != sk.Clients.Codex {
				v := sk.Clients
				r.Pending = &v
			}
			p.Enabled = p.Enabled || sk.Clients.Any()
			if r.Title == "" {
				r.Title = r.Name
			}
			st.Data[r.ID] = payload{Bundle: b, Baseline: sk.Digest}
			for _, c := range clients {
				dest := c + "/" + sk.Name

				if !sk.Clients.Has(c) || old.Installed[dest] != sk.Digest {
					continue
				}
				// 同名且摘要相同的多个候选无法确定归属，保留客户端原件。
				if prev, exists := claimed[dest]; exists {
					delete(st.Written, prev)
					continue
				}
				k := key(r.ID, c)
				st.Written[k] = receipt{ID: r.ID, Key: dest, Digest: sk.Digest}
				claimed[dest] = k
			}
			p.Resources = append(p.Resources, r)
		}
		st.Plugins = append(st.Plugins, p)
	}
	if len(old.Sources) == 0 && old.Instructions.Text == "" {
		st.Schema = catalogSchema
		return &st, nil
	}
	return &st, s.persist(&st)
}
