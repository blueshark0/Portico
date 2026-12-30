package plugins

import (
	"errors"
	"slices"

	skills "portico/internal/skills/infrastructure"
)

func (s *Service) snapshot(p Plugin) map[string]string {
	states := map[string]string{}
	for _, r := range p.Resources {
		if r.Kind == "skill" {
			switch r.Change {
			case "update", "remove", "changedConflict", "removedConflict":
				b, err := s.shared().Load(r.ID)
				if err != nil {
					states[r.ID] = "unreadable"
				} else {
					states[r.ID] = b.Digest()
				}
			}
		}
		for _, c := range clients {
			digest, e := s.inspect(r, c)
			if e != nil {
				digest = "unreadable"
			}
			states[key(r.ID, c)] = digest
		}
	}
	return states
}

func reviewTargets(st *library, p *Plugin, states map[string]string) {
	for i, r := range p.Resources {
		conflict := false
		for _, c := range clients {
			k := key(r.ID, c)
			cur := states[k]
			if cur != "" && cur != st.Written[k].Digest && r.Status[c] != "gatewayConflict" {
				r.Status[c] = "conflict"
				if st.Written[k].ID != "" || st.Failures[k] == "conflict" {
					conflict = true
				}
			}
		}
		if r.Kind == "skill" && (r.Change == "update" || r.Change == "remove") {
			if conflict || states[r.ID] != st.Data[r.ID].Baseline {
				if r.Change == "remove" {
					r.Change = "removedConflict"
				} else {
					r.Change = "changedConflict"
				}
			}
		}
		p.Resources[i] = r
	}
}

func (s *Service) deleteUpstreamSkill(tx *skills.SkillTransaction, st *library, p *Plugin, r Resource) error {
	target, err := s.shared().Path(r.ID)
	if err != nil {
		return err
	}
	for _, c := range clients {
		k := key(r.ID, c)
		if rec, ok := st.Written[k]; ok {
			cur, e := s.inspect(r, c)
			if e != nil {
				return e
			}
			if cur != "" {
				if cur != rec.Digest {
					return errors.New("stale")
				}
				path, e := s.shared().ClientPath(c, r.Name, false)
				if e != nil {
					return e
				}
				if e = tx.Unlink(path, target); e != nil {
					return e
				}
			}
			delete(st.Written, k)
		}
		delete(st.Failures, k)
	}
	if st.removed == nil {
		st.removed = map[string]string{}
	}
	st.removed[r.ID] = st.Data[r.ID].Baseline
	delete(st.Data, r.ID)
	delete(st.Failures, r.ID)
	p.Resources = slices.DeleteFunc(p.Resources, func(v Resource) bool { return v.ID == r.ID })
	return nil
}
