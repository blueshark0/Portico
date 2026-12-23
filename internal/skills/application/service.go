package application

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	d "portico/internal/skills/domain"
)

type Store interface {
	Load() (d.State, error)
	Save(d.State) error
	Commit(*d.State, d.Instructions, map[string]string, func() error) error
	Status(d.State, map[string]string) (map[string]string, map[string]string)
}

type Repository interface {
	Inspect(context.Context, d.Input, bool) (d.Snapshot, error)
	Advance(context.Context, d.Snapshot) error
}

type Service struct {
	mu         sync.Mutex
	store      Store
	repo       Repository
	proxy      func(string) (bool, error)
	pending    *plan
	generation int
}

type plan struct {
	token    string
	snapshot d.Snapshot
	restore  bool
}

func New(store Store, repo Repository, proxy func(string) (bool, error)) *Service {
	return &Service{store: store, repo: repo, proxy: proxy}
}

func lookup(st d.State, id string) (int, d.Source) {
	for i, v := range st.Sources {
		if v.ID == id {
			return i, v
		}
	}
	return -1, d.Source{}
}

func (s *Service) desired(st d.State) (map[string]string, error) {
	result := map[string]string{}
	proxy := map[string]bool{}
	names := map[string]bool{}
	for _, src := range st.Sources {
		for _, sk := range src.Skills {
			for _, c := range []string{"claude", "codex"} {
				if !sk.Clients.Has(c) {
					continue
				}
				if !sk.Supported.Has(c) {
					return nil, errors.New("unsupported client")
				}
				key := c + "/" + sk.Name
				if names[strings.ToLower(key)] {
					return nil, fmt.Errorf("duplicate skill: %s", key)
				}
				names[strings.ToLower(key)] = true
				if sk.Follow {
					if _, ok := proxy[c]; !ok {
						enabled, err := s.proxy(c)
						if err != nil {
							return nil, err
						}
						proxy[c] = enabled
					}
					if !proxy[c] {
						continue
					}
				}
				result[key] = sk.Digest
			}
		}
	}
	return result, nil
}

func (s *Service) List() (d.Catalog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.store.Load()
	if err != nil {
		return d.Catalog{}, err
	}
	want, err := s.desired(st)
	if err != nil {
		return d.Catalog{}, err
	}
	synced, issues := s.store.Status(st, want)
	return d.Catalog{Sources: st.Sources, Instructions: st.Instructions, Backups: slices.Sorted(maps.Keys(st.Previous)), Synced: synced, Issues: issues}, nil
}

func (s *Service) save(st d.State, before d.Instructions, advance func() error) error {
	used := map[string]bool{}
	for _, src := range append(slices.Clone(st.Sources), slices.Collect(maps.Values(st.Previous))...) {
		for _, skill := range src.Skills {
			used[skill.Digest] = true
		}
	}
	maps.DeleteFunc(st.Bundles, func(k string, _ d.Bundle) bool { return !used[k] })
	want, err := s.desired(st)
	if err != nil {
		return err
	}
	if err = s.store.Commit(&st, before, want, advance); err != nil {
		return err
	}
	s.pending = nil
	s.generation++
	return nil
}

func (s *Service) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.store.Load()
	if err != nil || len(st.Sources) == 0 && len(st.Installed) == 0 {
		return err
	}
	return s.save(st, st.Instructions, nil)
}

func input(v d.Source) d.Input {
	return d.Input{Kind: v.Kind, Location: v.Location, Branch: v.Branch, Subdir: v.Subdir, Daily: v.Daily}
}

func (s *Service) Preview(ctx context.Context, in d.Input, id string, restore bool) (d.Preview, error) {
	var empty d.Preview
	s.mu.Lock()
	st, err := s.store.Load()
	gen := s.generation
	s.mu.Unlock()
	if err != nil {
		return empty, err
	}
	_, old := lookup(st, id)
	if id != "" {
		if old.ID == "" || old.Kind == "manual" {
			return empty, errors.New("unknown source")
		}
		in = input(old)
	}
	var snap d.Snapshot
	if restore {
		prev, ok := st.Previous[id]
		if !ok {
			return empty, errors.New("no backup")
		}
		snap = d.Snapshot{Source: prev, Bundles: st.Bundles}
	} else {
		snap, err = s.repo.Inspect(ctx, in, id != "")
		if err != nil {
			return empty, err
		}
	}
	if id == "" {
		for _, existing := range st.Sources {
			if existing.Location == snap.Source.Location && existing.Branch == snap.Source.Branch && existing.Subdir == snap.Source.Subdir {
				return empty, errors.New("duplicate_source")
			}
		}
		snap.Source.ID = uuid.NewString()
	} else {
		snap.Source.ID = id
		if snap.Source.Remote != old.Remote {
			return empty, errors.New("branch_changed")
		}
		for i, sk := range snap.Source.Skills {
			sk.Clients = d.Clients{}
			for _, prior := range old.Skills {
				if sk.Name == prior.Name {
					sk.Clients = d.Clients{Claude: prior.Clients.Claude && sk.Supported.Claude, Codex: prior.Clients.Codex && sk.Supported.Codex}
					sk.Follow = prior.Follow
					break
				}
			}
			snap.Source.Skills[i] = sk
		}
	}
	var diff string
	if id != "" {
		diff = difference(st, old, snap)
	}
	changed := id == "" || diff != "" || old.Revision != snap.Source.Revision
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.generation != gen {
		return empty, errors.New("stale_preview")
	}
	if id != "" && !restore {
		if err = s.checked(id, changed, nil); err != nil {
			return empty, err
		}
	}
	token := uuid.NewString()
	s.pending = &plan{token, snap, restore}
	return d.Preview{Token: token, Source: snap.Source, Diff: diff, Changed: changed, FastForward: snap.Head != "" && snap.Head != snap.Source.Revision}, nil
}

func (s *Service) Apply(ctx context.Context, token string, clients map[string]d.Clients) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending
	if p == nil || p.token != token {
		return errors.New("stale_preview")
	}
	st, err := s.store.Load()
	if err != nil {
		return err
	}
	src := p.snapshot.Source
	src.Skills = slices.Clone(src.Skills)
	for i, sk := range src.Skills {
		src.Skills[i].Clients = clients[sk.Name]
	}
	i, old := lookup(st, src.ID)
	src.Checked = time.Now().Unix()
	src.Available = false
	src.Problem = ""
	if i >= 0 {
		src.Daily = old.Daily
		st.Previous[src.ID] = old
		st.Sources[i] = src
	} else {
		st.Sources = append(st.Sources, src)
	}
	maps.Copy(st.Bundles, p.snapshot.Bundles)
	var advance func() error
	if !p.restore && src.Kind == "clone" {
		advance = func() error { return s.repo.Advance(ctx, p.snapshot) }
	}
	return s.save(st, st.Instructions, advance)
}

func (s *Service) Configure(id string, targets map[string]d.Clients, follow map[string]bool, daily bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.store.Load()
	if err != nil {
		return err
	}
	i, src := lookup(st, id)
	if i < 0 {
		return errors.New("unknown source")
	}
	for j, sk := range src.Skills {
		if v, ok := targets[sk.Name]; ok {
			src.Skills[j].Clients = v
		}
		if v, ok := follow[sk.Name]; ok {
			src.Skills[j].Follow = v
		}
	}
	st.Sources[i].Daily = daily
	return s.save(st, st.Instructions, nil)
}

func (s *Service) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.store.Load()
	if err != nil {
		return err
	}
	i, _ := lookup(st, id)
	if i < 0 {
		return errors.New("unknown source")
	}
	st.Sources = slices.Delete(st.Sources, i, i+1)
	delete(st.Previous, id)
	return s.save(st, st.Instructions, nil)
}

func (s *Service) SetInstructions(v d.Instructions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.store.Load()
	if err != nil {
		return err
	}
	old := st.Instructions
	if strings.TrimSpace(v.Text) == "" && v.Clients.Any() {
		return errors.New("empty instructions")
	}
	st.Instructions = v
	return s.save(st, old, nil)
}

func (s *Service) checked(id string, changed bool, problem error) error {
	st, err := s.store.Load()
	if err != nil {
		return err
	}
	i, _ := lookup(st, id)
	if i < 0 {
		return nil
	}
	v := &st.Sources[i]
	v.Checked = time.Now().Unix()
	v.Available = changed
	v.Problem = ""
	if problem != nil {
		v.Problem = problem.Error()
	}
	return s.store.Save(st)
}

// 自动检查只写检查结果，不创建待确认操作，也不推进分支或写入客户端。
func (s *Service) CheckDue(ctx context.Context) {
	s.mu.Lock()
	st, err := s.store.Load()
	gen := s.generation
	s.mu.Unlock()
	if err != nil {
		return
	}
	for _, src := range st.Sources {
		if !src.Daily || src.Kind == "manual" || time.Since(time.Unix(src.Checked, 0)) < 24*time.Hour {
			continue
		}
		snap, problem := s.repo.Inspect(ctx, input(src), true)
		if ctx.Err() != nil {
			return
		}
		changed := problem == nil && (src.Revision != snap.Source.Revision || difference(st, src, snap) != "")
		s.mu.Lock()
		if gen == s.generation {
			_ = s.checked(src.ID, changed, problem)
		}
		s.mu.Unlock()
	}
}
