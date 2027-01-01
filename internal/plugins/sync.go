package plugins

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	syncdomain "portico/internal/configsync/domain"
	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
)

type syncCatalog struct {
	Plugins      []syncPlugin
	Instructions d.Instructions
	Sections     map[string]string
}

type syncPlugin struct {
	ID, Name, Kind, Version string
	Source                  d.Input
	Enabled, Archived       bool
	Pending                 *d.Clients
	Resources               []syncResource
}

type syncResource struct {
	decoded                       payload
	ID, Kind, Name, Title, Origin string
	Selected                      bool
	Pending                       *d.Clients
	Baseline, ManifestClient      string
	Bundle                        d.Bundle        `json:",omitempty"`
	Server                        *m.McpServer    `json:",omitempty"`
	Override                      *ServerOverride `json:",omitempty"`
	OAuthOverride                 *oauthIdentity  `json:",omitempty"`
	Blocked                       bool            `json:",omitempty"`
}

var errSyncCatalog = errors.New("sync_plugin_invalid")
var errSyncConflict = errors.New("sync_plugin_conflict")

func (s *Service) ExportSync() (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return nil, err
	}
	return s.exportSync(st, nil)
}

func (s *Service) exportSync(st *library, digests map[skillLocation]string) (json.RawMessage, error) {
	out := syncCatalog{Plugins: []syncPlugin{}, Instructions: st.Instructions, Sections: st.Sections}
	bundleBytes := 0
	for _, p := range st.Plugins {
		if p.Removing != nil {
			return nil, errors.New("sync_plugin_unfinished")
		}
		plugin := syncPlugin{ID: p.ID, Name: p.Name, Kind: p.Kind, Version: p.Version, Source: p.Source, Enabled: p.Enabled, Archived: p.Archived, Pending: p.Pending, Resources: []syncResource{}}
		for _, r := range p.Resources {
			v := st.Data[r.ID]
			item := syncResource{ID: r.ID, Kind: r.Kind, Name: r.Name, Title: r.Title, Origin: r.Origin, Selected: r.Selected, Pending: r.Pending, Baseline: v.Baseline, ManifestClient: v.ManifestClient, Override: v.Override, OAuthOverride: v.OAuthOverride, Blocked: st.blocked(r)}
			if r.Kind == "skill" {
				bundle, err := s.shared().Load(p.ID, r.Name)
				if err != nil {
					return nil, err
				}
				for _, f := range bundle {
					bundleBytes += len(f.Data)
				}
				if bundleBytes > syncdomain.MaxSnapshotBytes*9/16 {
					return nil, errors.New("sync_oversize")
				}
				if digests != nil {
					digests[skillLocation{p.ID, r.Name}] = bundle.Digest()
				}
				item.Bundle = bundle
			} else {
				server, err := st.exportSyncServer(r, v.Server)
				if err != nil {
					return nil, err
				}
				item.Server = server
			}
			plugin.Resources = append(plugin.Resources, item)
		}
		out.Plugins = append(out.Plugins, plugin)
	}
	return json.Marshal(out)
}

func (st *library) exportSyncServer(r Resource, source *m.McpServer) (*m.McpServer, error) {
	var server m.McpServer
	if r.LegacyID != 0 {
		var ok bool
		server, ok = st.legacyServer(r)
		if !ok {
			return nil, errSyncConflict
		}
	} else {
		server = *source
	}
	server.ID, server.Enabled = 0, true
	server.CreatedAt, server.UpdatedAt = time.Time{}, time.Time{}
	return &server, nil
}

func validSyncBundle(b d.Bundle) bool {
	if _, ok := b["SKILL.md"]; !ok || len(b) > 3000 {
		return false
	}
	total := 0
	names := map[string]bool{}
	for path, f := range b {
		total += len(f.Data)
		key := strings.ToLower(path)
		if total > 32<<20 || f.Data == nil || !fs.ValidPath(path) || !filepath.IsLocal(path) || path == "." {
			return false
		}
		if strings.ContainsAny(path, "\\:\x00") || slices.Contains(strings.Split(key, "/"), ".git") || names[key] {
			return false
		}
		names[key] = true
	}
	for path := range names {
		for pos := strings.LastIndexByte(path, '/'); pos >= 0; pos = strings.LastIndexByte(path, '/') {
			path = path[:pos]
			if names[path] {
				return false
			}
		}
	}
	return true
}

func (item syncResource) validatedPayload() (payload, error) {
	v := payload{Baseline: item.Baseline, ManifestClient: item.ManifestClient, Override: item.Override, OAuthOverride: item.OAuthOverride}
	switch item.Kind {
	case "skill":
		if !d.ValidName(item.Name) || item.Server != nil || item.Override != nil || item.OAuthOverride != nil || item.Blocked || !validSyncBundle(item.Bundle) {
			return payload{}, errSyncCatalog
		}
		v.BundleDigest = item.Bundle.Digest()
	case "mcp":
		v.Server = item.Server
		if item.Bundle != nil || v.Server == nil || v.Server.ID != 0 || v.Server.Name != item.Name || v.Server.Validate() != nil || strings.EqualFold(item.Name, "portico") {
			return payload{}, errSyncCatalog
		}
		if (v.Override != nil || v.OAuthOverride != nil) && item.Origin != "source" || !v.validOverride() {
			return payload{}, errSyncCatalog
		}
		srv := v.effectiveServer()
		if v.OAuthOverride != nil && clientInfo(srv) == nil || srv.Validate() != nil {
			return payload{}, errSyncCatalog
		}
	default:
		return payload{}, errSyncCatalog
	}
	return v, nil
}

func decodeSync(raw json.RawMessage) (*syncCatalog, syncdomain.PluginDetails, error) {
	var catalog syncCatalog
	var info syncdomain.PluginDetails
	if json.Unmarshal(raw, &catalog) != nil || catalog.Plugins == nil || catalog.Sections == nil {
		return nil, info, errSyncCatalog
	}
	for c := range catalog.Sections {
		if !slices.Contains(clients, c) {
			return nil, info, errSyncCatalog
		}
	}
	add := func(group, id, label string, v any) {
		info.Items = append(info.Items, syncdomain.InventoryItem{Group: group, ID: id, Name: label, Digest: hash(v)})
	}
	if catalog.Instructions.Text != "" {
		add("instructions", "global", "global", catalog.Instructions)
	}
	for _, c := range clients {
		if txt := catalog.Sections[c]; txt != "" {
			add("instructions", c, c, txt)
		}
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for _, p := range catalog.Plugins {
		id, name := strings.ToLower(p.ID), strings.ToLower(strings.TrimSpace(p.Name))
		if !d.ValidName(p.ID) || id == "skills" || id == "bundles" || ids[id] || name == "" || names[name] {
			return nil, info, errSyncCatalog
		}
		ids[id], names[name] = true, true
		meta := p
		meta.Resources = nil
		add("plugins", p.ID, p.Name, meta)
		if p.Source.Location != "" && p.Source.Kind != "github" && p.Source.Kind != "git" {
			info.LocalSources = append(info.LocalSources, p.Name)
		}
		seen := map[string]bool{}
		for i, r := range p.Resources {
			k := r.Kind + "/" + strings.ToLower(r.Name)
			rid := strings.ToLower(r.ID)
			if !d.ValidName(r.ID) || ids[rid] || seen[k] {
				return nil, info, errSyncCatalog
			}
			ids[rid], seen[k] = true, true
			v, err := r.validatedPayload()
			if err != nil {
				return nil, info, err
			}
			p.Resources[i].decoded = v
			label := p.Name + " / " + r.Name
			add(r.Kind, r.ID, label, []any{p.ID, r})
			if srv := v.effectiveServer(); srv != nil {
				if srv.Type == m.ServerTypeStdio {
					info.Commands = append(info.Commands, label+" · "+endpointHint(v))
				}
				if clientInfo(srv) != nil {
					info.OAuth = append(info.OAuth, label)
				}
			}
		}
	}
	return &catalog, info, nil
}

func (s *Service) InspectSync(raw json.RawMessage, restore bool) (syncdomain.PluginDetails, error) {
	catalog, info, err := decodeSync(raw)
	if err != nil || !restore {
		return info, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return info, err
	}
	plan, err := s.planSync(st, catalog)
	if err == nil {
		info.Conflicts = plan.conflicts
	}
	return info, err
}

func (r syncResource) resource(v payload) Resource {
	res := Resource{ID: r.ID, Name: r.Name, Kind: r.Kind, Title: r.Title, Origin: r.Origin, Selected: r.Selected, Pending: r.Pending, Endpoint: endpointHint(v)}
	if r.Kind == "skill" {
		res.Files = slices.Sorted(maps.Keys(r.Bundle))
	}
	return res
}
