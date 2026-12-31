package plugins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	proxy "portico/internal/platformproxy/infrastructure"
)

type RemovalReview struct {
	Token        string   `json:"token"`
	Personal     []string `json:"personal"`
	Unregistered []string `json:"unregistered"`
	Modified     []string `json:"modified"`
}

func (s *Service) reviewRemoval(st *library, p *Plugin) (RemovalReview, map[string]string, error) {
	result := RemovalReview{Personal: []string{}, Unregistered: []string{}, Modified: []string{}}
	digests := map[string]string{}
	names := map[string]bool{}
	for _, r := range p.Resources {
		if r.Kind != "skill" {
			continue
		}
		names[r.Name] = true
		if r.Origin == "personal" {
			result.Personal = append(result.Personal, r.Name)
		}
	}
	entries, err := s.shared().Entries(p.ID)
	if err != nil {
		return result, nil, err
	}
	for _, e := range entries {
		if !names[e.Name()] {
			result.Unregistered = append(result.Unregistered, e.Name())
		}
	}
	if len(result.Personal)+len(result.Unregistered) > 0 {
		return result, nil, nil
	}
	for _, r := range p.Resources {
		if r.Kind != "skill" {
			continue
		}
		b, err := s.shared().Load(p.ID, r.Name)
		if err != nil {
			return result, nil, fmt.Errorf("invalid_skill_snapshot · %s", r.Name)
		}
		digest := b.Digest()
		digests[r.ID] = digest
		if r.Origin == "source" && digest != st.Data[r.ID].Baseline {
			result.Modified = append(result.Modified, r.Name)
		}
	}
	result.Token = hash([]any{p, digests, result.Modified})
	return result, digests, nil
}

func (s *Service) ReviewRemoval(id string) (RemovalReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return RemovalReview{}, err
	}
	p := st.find(id)
	if p == nil {
		return RemovalReview{}, errors.New("invalid_target")
	}
	review, _, err := s.reviewRemoval(st, p)
	return review, err
}

func (s *Service) Remove(id, rid, token string) (Catalog, error) {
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
	if pending := p.Removing; pending != nil && pending.ResourceID != rid {
		return Catalog{}, errors.New("unfinished")
	}
	if rid != "" {
		r := p.item(rid)
		if r == nil || r.Origin == "source" {
			return Catalog{}, errors.New("protected")
		}
	}
	var digests map[string]string
	if rid == "" {
		var review RemovalReview
		review, digests, err = s.reviewRemoval(st, p)
		if err != nil {
			return Catalog{}, err
		}
		if len(review.Personal) > 0 {
			return Catalog{}, errors.New("personal_skills")
		}
		if len(review.Unregistered) > 0 {
			return Catalog{}, errors.New("unregistered_skills")
		}
		if token == "" && len(review.Modified) > 0 {
			return Catalog{}, errors.New("modified_skills")
		}
		if token != "" && token != review.Token {
			return Catalog{}, errors.New("stale")
		}
	}
	if p.Removing == nil {
		p.Removing = &Removal{ResourceID: rid}
	}

	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	var failed []string
	var retired []int64
	for _, r := range p.Resources {
		if rid != "" && rid != r.ID {
			continue
		}
		// 上次卸载已经删除或跳过的旧服务，不因其他资源失败而重复处理。
		if _, exists := st.legacy[r.LegacyID]; r.LegacyID != 0 && exists && !st.Unmanaged[r.LegacyID] {
			if _, ok := st.legacyServer(r); !ok {
				if st.Unmanaged == nil {
					st.Unmanaged = map[int64]bool{}
				}
				st.Unmanaged[r.LegacyID] = true
				p.Removing.Skipped = append(p.Removing.Skipped, r.Name+" · conflict")
			} else if err = s.Legacy.Delete(context.Background(), r.LegacyID); err != nil {
				failed = append(failed, r.Name+" · ioError")
				continue
			} else {
				delete(st.legacy, r.LegacyID)
			}
		}
		if srv := st.Data[r.ID].Server; srv != nil {
			retired = append(retired, srv.ID)
		}
		for _, c := range clients {
			k := key(r.ID, c)
			delete(st.Failures, k)
			if _, ok := st.Written[k]; !ok {
				continue
			}
			err = s.attempt(st, p.ID, r, c, false)
			if err == nil {
				continue
			}
			if errors.Is(err, proxy.ErrEntryConflict) {
				p.Removing.Skipped = append(p.Removing.Skipped, c+"/"+r.target(c)+" · conflict")
				delete(st.Written, k)
				delete(st.Failures, k)
				continue
			}
			failed = append(failed, c+"/"+r.target(c)+" · "+st.Failures[k])
		}
	}
	notes := p.Removing.Skipped
	if len(failed) > 0 {
		if err = s.persist(st); err != nil {
			return Catalog{}, err
		}
		s.bind(st)
		return s.view(st, id, append(notes, failed...)), nil
	}
	p.Removing = nil
	p.Resources = slices.DeleteFunc(p.Resources, func(r Resource) bool {
		if rid != "" && r.ID != rid {
			return false
		}
		if r.Kind == "skill" {
			digest := digests[r.ID]
			if rid != "" {
				if b, e := s.shared().Load(id, r.Name); e == nil {
					digest = b.Digest()
				}
			}
			if digest != "" && (r.Origin == "source" || digest == st.Data[r.ID].BundleDigest) {
				st.removeSkill(p.ID, r.Name, digest)
			} else {
				notes = append(notes, r.Name+" · keptModified")
			}
		}
		delete(st.Data, r.ID)
		delete(st.Failures, r.ID)
		return true
	})
	focus := id
	if len(p.Resources) == 0 {
		st.Plugins = slices.DeleteFunc(st.Plugins, func(q Plugin) bool { return q.ID == id })
		focus = ""
	}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	if focus == "" {
		if entries, e := s.shared().Entries(id); e == nil && len(entries) == 0 {
			dir, _ := s.shared().Directory(id)
			if os.Remove(dir) == nil {
				_ = os.Remove(filepath.Dir(dir))
			}
		}
	}
	if s.OAuth != nil {
		for _, sid := range retired {
			if err = s.OAuth.Clear(context.Background(), sid); err != nil {
				notes = append(notes, "OAuth · failed")
			}
		}
	}
	s.bind(st)
	return s.view(st, focus, notes), nil
}
