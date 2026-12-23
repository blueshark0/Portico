package application

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"github.com/pmezard/go-difflib/difflib"
	d "portico/internal/skills/domain"
)

func difference(st d.State, prior d.Source, snap d.Snapshot) string {
	old := map[string]d.Skill{}
	for _, sk := range prior.Skills {
		old[sk.Name] = sk
	}
	var out strings.Builder
	for _, sk := range snap.Source.Skills {
		before := old[sk.Name]
		delete(old, sk.Name)
		if sk.Digest == before.Digest && before.Version == sk.Version && before.Plugin == sk.Plugin && before.Supported == sk.Supported {
			continue
		}
		fmt.Fprintf(&out, "%s / %s   %s → %s\n", sk.Plugin, sk.Name, before.Version, sk.Version)
		a, b := st.Bundles[before.Digest], snap.Bundles[sk.Digest]
		paths := slices.Clone(sk.Files)
		for path := range a {
			if _, ok := b[path]; !ok {
				paths = append(paths, path)
			}
		}
		for _, path := range paths {
			left, right := a[path], b[path]
			if string(left.Data) == string(right.Data) && left.Executable == right.Executable {
				continue
			}
			fmt.Fprintln(&out, path)
			if len(left.Data)+len(right.Data) > 128<<10 || !utf8.Valid(left.Data) || !utf8.Valid(right.Data) {
				fmt.Fprintf(&out, "%d → %d bytes\n", len(left.Data), len(right.Data))
				continue
			}
			if left.Executable != right.Executable {
				fmt.Fprintf(&out, "executable: %t → %t\n", left.Executable, right.Executable)
			}
			patch, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: difflib.SplitLines(string(left.Data)), B: difflib.SplitLines(string(right.Data)), Context: 3})
			out.WriteString(patch)
			if out.Len() > 512<<10 {
				return out.String() + "\n…"
			}
		}
	}
	for _, sk := range old {
		fmt.Fprintf(&out, "- %s / %s\n", sk.Plugin, sk.Name)
	}
	return out.String()
}

func (s *Service) SaveDraft(v d.Draft) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !d.ValidName(v.Name) || strings.TrimSpace(v.Description) == "" || strings.TrimSpace(v.Body) == "" || len(v.Description) > 8192 || len(v.Body)+len(v.Template) > 1<<20 {
		return errors.New("invalid_skill")
	}
	st, err := s.store.Load()
	if err != nil {
		return err
	}
	meta, err := yaml.Marshal(map[string]string{"name": v.Name, "description": v.Description})
	if err != nil {
		return err
	}
	bundle := d.Bundle{"SKILL.md": {Data: []byte("---\n" + string(meta) + "---\n" + v.Body)}}
	files := []string{"SKILL.md"}
	if v.Template != "" {
		bundle["template.md"] = d.File{Data: []byte(v.Template)}
		files = append(files, "template.md")
	}
	if v.Title == "" {
		v.Title = v.Name
	}
	skill := d.Skill{Name: v.Name, Title: v.Title, Description: v.Description, Clients: v.Clients, Supported: d.Clients{Claude: true, Codex: true}, Follow: v.Follow, Digest: bundle.Digest(), Files: files}
	src := d.Source{ID: v.ID, Kind: "manual", Location: v.Title, Skills: []d.Skill{skill}}
	if v.ID != "" {
		i, prev := lookup(st, v.ID)
		if i < 0 || prev.Kind != "manual" {
			return errors.New("invalid_skill")
		}
		st.Sources[i] = src
	} else {
		src.ID = uuid.NewString()
		st.Sources = append(st.Sources, src)
	}
	st.Bundles[skill.Digest] = bundle
	return s.save(st, st.Instructions, nil)
}

func (s *Service) File(id, name, path string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.store.Load()
	if err != nil {
		return "", err
	}
	_, source := lookup(st, id)
	for _, sk := range source.Skills {
		if sk.Name != name {
			continue
		}
		if entry, ok := st.Bundles[sk.Digest][path]; ok && utf8.Valid(entry.Data) {
			return string(entry.Data), nil
		}
	}
	return "", errors.New("unavailable file")
}
