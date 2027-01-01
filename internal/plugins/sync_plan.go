package plugins

import (
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

type syncPlan struct {
	next      *library
	conflicts []string
	bundles   map[skillLocation]d.Bundle
	remove    map[string]string
	add       []syncLink
}

type syncLink struct{ client, name, target string }

func (s *Service) planSync(st *library, catalog *syncCatalog) (*syncPlan, error) {
	next := &library{Schema: catalogSchema, Next: st.Next, Plugins: []Plugin{}, Data: map[string]payload{}, Written: map[string]receipt{}, Failures: map[string]string{}, Instructions: catalog.Instructions, Sections: catalog.Sections, Gateway: st.Gateway, Unmanaged: st.Unmanaged, legacy: st.legacy, Generation: uuid.NewString()}
	plan := &syncPlan{next: next, bundles: map[skillLocation]d.Bundle{}, remove: map[string]string{}}
	for _, src := range catalog.Plugins {
		p := Plugin{ID: src.ID, Kind: src.Kind, Name: src.Name, Source: src.Source, Version: src.Version, Enabled: src.Enabled, Archived: src.Archived, Pending: src.Pending, Resources: []Resource{}}
		for _, item := range src.Resources {
			v := item.decoded
			r := item.resource(v)
			if r.Kind == "skill" {
				plan.bundles[skillLocation{src.ID, r.Name}] = item.Bundle
			} else {
				s.assignServer(st, next, p, &r, &v)
				if item.Blocked {
					next.Failures[r.ID] = "gatewayConflict"
				}
			}
			next.Data[r.ID] = v
			p.Resources = append(p.Resources, r)
		}
		next.Plugins = append(next.Plugins, p)
	}
	if err := s.checkLocalResources(st, plan); err != nil {
		return nil, err
	}
	s.planSkillLinks(st, plan)
	for _, client := range clients {
		prev, want := st.Sections[client], next.Sections[client]
		if prev == want {
			continue
		}
		if err := (skills.Store{Home: s.home}).CheckInstructions(client, prev, want); err != nil {
			plan.conflicts = append(plan.conflicts, client+" / "+map[string]string{"codex": "AGENTS.md", "claude": "CLAUDE.md"}[client])
		}
	}
	active := map[string]bool{}
	for _, p := range next.Plugins {
		for _, r := range p.Resources {
			enabled := r.Kind == "mcp" && p.Enabled && r.Selected && p.Pending == nil && r.Pending == nil && !next.blocked(r)
			if !enabled {
				continue
			}
			if active[r.Name] || next.collides(r) {
				plan.conflicts = append(plan.conflicts, "MCP / "+r.Name)
			}
			active[r.Name] = true
		}
	}
	slices.Sort(plan.conflicts)
	plan.conflicts = slices.Compact(plan.conflicts)
	return plan, nil
}

func (s *Service) assignServer(st, next *library, p Plugin, r *Resource, v *payload) {
	prev := st.find(p.ID).item(r.ID)
	if prev != nil && prev.Kind == "mcp" {
		old := st.Data[r.ID]
		if prev.LegacyID != 0 {
			if srv, ok := st.legacyServer(*prev); ok && sameServer(&srv, v.effectiveServer()) && srv.Enabled == (p.Enabled && r.Selected) {
				r.LegacyID = prev.LegacyID
				*v = old
				return
			}
		} else if sameServer(old.effectiveServer(), v.effectiveServer()) {
			v.Server.ID = old.Server.ID
			return
		}
	}
	next.Next--
	for s.OAuth != nil && s.OAuth.HasCredential(next.Next) {
		next.Next--
	}
	v.Server.ID = next.Next
}

func sameServer(a, b *m.McpServer) bool {
	if a == nil || b == nil {
		return false
	}
	x, y := *a, *b
	x.ID, x.Enabled, x.Position, x.CreatedAt, x.UpdatedAt = y.ID, y.Enabled, y.Position, y.CreatedAt, y.UpdatedAt
	return hash(x) == hash(y)
}

func (s *Service) checkLocalResources(st *library, plan *syncPlan) error {
	known := map[string]map[string]bool{}
	for _, p := range st.Plugins {
		known[p.ID] = map[string]bool{}
		incoming := plan.next.find(p.ID)
		for _, r := range p.Resources {
			replacement := incoming.item(r.ID)
			if r.LegacyID != 0 && (replacement == nil || replacement.LegacyID != r.LegacyID) {
				plan.conflicts = append(plan.conflicts, "MCP / "+r.Name)
			}
			if r.Kind != "skill" {
				continue
			}
			if r.Origin == "personal" && (replacement == nil || replacement.Origin != "personal" || replacement.Kind != "skill" || replacement.Name != r.Name) {
				plan.conflicts = append(plan.conflicts, p.Name+" / "+r.Name)
			}
			known[p.ID][r.Name] = true
		}
	}
	checked := map[string]bool{}
	for _, p := range append(slices.Clone(st.Plugins), plan.next.Plugins...) {
		if checked[p.ID] {
			continue
		}
		checked[p.ID] = true
		names := known[p.ID]
		entries, err := s.shared().Entries(p.ID)
		if err != nil {
			return err
		}
		incoming := plan.next.find(p.ID)
		for _, e := range entries {
			if incoming == nil {
				if !names[e.Name()] {
					plan.conflicts = append(plan.conflicts, p.Name+" / "+e.Name())
				}
				continue
			}
			for _, r := range incoming.Resources {
				if r.Kind == "skill" && strings.EqualFold(e.Name(), r.Name) && (!names[r.Name] || e.Name() != r.Name) {
					plan.conflicts = append(plan.conflicts, p.Name+" / "+e.Name())
				}
			}
		}
	}
	return nil
}

func (s *Service) planSkillLinks(st *library, plan *syncPlan) {
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			for _, client := range clients {
				rec, ok := st.Written[key(r.ID, client)]
				if !ok {
					continue
				}
				cur, err := s.inspect(p.ID, r, client)
				if r.Kind != "skill" || err != nil || cur != "" && cur != rec.Digest {
					plan.conflicts = append(plan.conflicts, client+" / "+r.Name)
					continue
				}
				if cur != "" {
					path, _ := s.shared().ClientPath(client, r.Name, false)
					target, _ := s.shared().Path(p.ID, r.Name)
					plan.remove[path] = target
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, p := range plan.next.Plugins {
		for _, r := range p.Resources {
			if r.Kind != "skill" {
				continue
			}
			for _, client := range clients {
				if !p.enabledFor(r, client) {
					continue
				}
				path, err := s.shared().ClientPath(client, r.Name, false)
				target, e := s.shared().Path(p.ID, r.Name)
				if err != nil || e != nil || seen[strings.ToLower(path)] {
					plan.conflicts = append(plan.conflicts, client+" / "+r.Name)
					continue
				}
				seen[strings.ToLower(path)] = true
				if owned := plan.remove[path]; owned == target {
					delete(plan.remove, path)
				} else {
					if _, err = os.Lstat(path); owned == "" && !os.IsNotExist(err) {
						plan.conflicts = append(plan.conflicts, client+" / "+r.Name)
						continue
					}
					plan.add = append(plan.add, syncLink{client, r.Name, target})
				}
				plan.next.Written[key(r.ID, client)] = skillReceipt(r, client)
			}
		}
	}
}
