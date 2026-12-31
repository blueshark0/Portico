package plugins

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	d "portico/internal/skills/domain"
)

type LocalSkill struct {
	Name  string `json:"name"`
	Issue string `json:"issue"`
}

type LocalScan struct {
	Token     string       `json:"token"`
	Directory string       `json:"directory"`
	Items     []LocalSkill `json:"items"`
}

type registration struct {
	Digest string
	Files  []string
}

func (s *Service) scan(st *library, id string) (LocalScan, map[string]registration, error) {
	p := st.find(id)
	if p == nil || p.Removing != nil {
		return LocalScan{}, nil, errors.New("invalid_target")
	}
	dir, err := s.shared().Directory(id)
	if err != nil {
		return LocalScan{}, nil, err
	}
	entries, err := s.shared().Entries(id)
	if err != nil {
		return LocalScan{}, nil, err
	}
	scan := LocalScan{Directory: dir, Items: []LocalSkill{}}
	known := map[string]bool{}
	counts := map[string]int{}
	for _, r := range p.Resources {
		if r.Kind == "skill" {
			known[r.Name] = true
		}
	}
	for _, e := range entries {
		counts[strings.ToLower(e.Name())]++
	}
	candidates := map[string]registration{}
	for _, entry := range entries {
		name := entry.Name()
		if known[name] {
			continue
		}
		item := LocalSkill{Name: name}
		if counts[strings.ToLower(name)] > 1 || slices.ContainsFunc(p.Resources, func(r Resource) bool { return r.Kind == "skill" && strings.EqualFold(name, r.Name) }) {
			item.Issue = "skill_path_conflict"
		} else if !entry.IsDir() || !d.ValidName(name) {
			item.Issue = "invalid_skill_snapshot"
		} else {
			b, e := s.shared().Load(id, name)
			raw := b["SKILL.md"].Data
			doc, parseErr := parseDoc(string(raw))
			switch {
			case e != nil:
				item.Issue = "invalid_skill_snapshot"
			case parseErr != nil || !utf8.Valid(raw) || strings.TrimSpace(doc.Body) == "":
				item.Issue = "invalid_skill"
			case name != doc.Name:
				item.Issue = "skill_name_mismatch"
			default:
				candidates[name] = registration{Digest: b.Digest(), Files: slices.Sorted(maps.Keys(b))}
			}
		}
		scan.Items = append(scan.Items, item)
	}
	scan.Token = hash([]any{p, scan.Items, candidates})
	return scan, candidates, nil
}

func (s *Service) ScanLocalSkills(id string) (LocalScan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return LocalScan{}, err
	}
	scan, _, err := s.scan(st, id)
	return scan, err
}

func (s *Service) RegisterLocalSkills(id, token string) (Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Catalog{}, err
	}
	scan, candidates, err := s.scan(st, id)
	if err != nil {
		return Catalog{}, err
	}
	if token != scan.Token {
		return Catalog{}, errors.New("stale")
	}
	p := st.find(id)
	origin := "personal"
	if p.Kind == "custom" {
		origin = "custom"
	}
	for _, item := range scan.Items {
		if item.Issue == "skill_path_conflict" {
			return Catalog{}, fmt.Errorf("skill_path_conflict · %s", item.Name)
		}
		if item.Issue != "" {
			continue
		}
		candidate := candidates[item.Name]
		st.add(p, Resource{Kind: "skill", Name: item.Name, Title: item.Name, Origin: origin, Files: candidate.Files}, payload{BundleDigest: candidate.Digest})
	}
	if len(candidates) == 0 {
		return Catalog{}, errors.New("stale")
	}
	if err = s.persist(st); err != nil {
		return Catalog{}, err
	}
	return s.view(st, id, nil), nil
}
