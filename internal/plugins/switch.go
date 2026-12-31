package plugins

import (
	"errors"

	d "portico/internal/skills/domain"
)

func (s *Service) SwitchPlugins(changes map[string]bool) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	var off, on []*Plugin
	var focus string
	matched := 0
	for i := range st.Plugins {
		p := &st.Plugins[i]
		enabled, ok := changes[p.ID]
		if !ok {
			continue
		}
		matched++
		if p.Pending != nil {
			return Catalog{}, errors.New("invalid_target")
		}
		if p.Removing != nil {
			return Catalog{}, errors.New("unfinished")
		}
		if len(changes) == 1 {
			focus = p.ID
		}
		if p.Enabled == enabled {
			continue
		}
		if enabled {
			on = append(on, p)
		} else {
			off = append(off, p)
		}
	}
	if matched != len(changes) {
		return Catalog{}, errors.New("invalid_target")
	}
	if len(off)+len(on) == 0 {
		return s.view(st, focus, nil), nil
	}
	if st.Schema < catalogSchema {
		if err = s.persist(st); err != nil {
			return Catalog{}, err
		}
	}
	ordered := append(off, on...)
	for _, p := range ordered {
		p.Enabled = changes[p.ID]
		st.checkGatewayNames(p, "")
	}
	st.batch = s.planSwitch(st, ordered)
	if err = s.saveSwitchState(st); err != nil {
		return Catalog{}, err
	}
	var notes []string
	for _, p := range ordered {
		for _, note := range s.deliverPlugin(st, p, "", "") {
			if focus == "" {
				note = p.Name + " / " + note
			}
			notes = append(notes, note)
		}
	}
	st.batch = nil
	err = s.saveSwitchState(st)
	s.bind(st)
	if err != nil {
		return Catalog{}, err
	}
	return s.view(st, focus, notes), nil
}

func (s *Service) planSwitch(st *library, ordered []*Plugin) *switchBatch {
	batch := &switchBatch{Links: map[string]d.Clients{}}
	releasing := map[string]bool{}
	for _, p := range ordered {
		for _, r := range p.Resources {
			if r.Kind != "skill" || p.Enabled && (!r.Selected || r.Pending != nil) {
				continue
			}
			var links d.Clients
			for _, c := range clients {
				owned := st.Written[key(r.ID, c)].ID != ""
				if p.Enabled == owned {
					continue
				}
				dest := c + "/" + r.Name
				if !p.Enabled {
					releasing[dest] = true
				} else {
					cur, err := s.inspect(p.ID, r, c)
					if err != nil || cur != "" && (!releasing[dest] || cur == linkReceipt(r.ID)) {
						continue
					}
				}
				set(&links, c, true)
			}
			if links.Any() {
				batch.Links[r.ID] = links
			}
		}
	}
	return batch
}
