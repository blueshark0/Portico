package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	d "portico/internal/skills/domain"
)

func TestMigrateSharedSkillsWithSwitchState(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	r := Resource{ID: "old-id", Kind: "skill", Name: "report", Origin: "source", Selected: true}
	p := Plugin{ID: "owner", Kind: "official", Name: "Reports", Resources: []Resource{r}}
	original := skill("report").Source
	baseline := d.Bundle{"SKILL.md": {Data: []byte(original)}}.Digest()
	st := library{Schema: 4, Plugins: []Plugin{p}, Written: map[string]receipt{}, Failures: map[string]string{}, Data: map[string]payload{r.ID: {BundleDigest: baseline, Baseline: baseline}}}
	raw, err := json.Marshal(st)
	check(t, err)
	put(t, s.path(), string(raw))
	st.lastSaved = raw
	st.Plugins[0].Enabled = true
	old := filepath.Join(s.home, ".portico", "plugins", "skills", r.ID)
	put(t, filepath.Join(old, "SKILL.md"), original+" local")
	put(t, filepath.Join(old, "scripts", "run"), "local")
	external := t.TempDir()
	for _, c := range clients {
		path, e := s.shared().ClientPath(c, r.Name, true)
		check(t, e)
		target := old
		if c == "claude" {
			target = external
		}
		check(t, os.Symlink(target, path))
		st.Written[key(r.ID, c)] = skillReceipt(r, c)
	}
	delete(st.Written, key(r.ID, "codex"))
	st.batch = &switchBatch{Links: map[string]d.Clients{r.ID: {Codex: true}}}
	check(t, s.saveSwitchState(&st))
	state := readFile(t, s.statePath())
	target, err := s.shared().Path(p.ID, r.Name)
	check(t, err)
	put(t, filepath.Join(target, "SKILL.md"), "occupied")
	if s.Start() == nil || readFile(t, s.path()) != string(raw) || readFile(t, s.statePath()) != state {
		t.Fatal("overwrote occupied directory or state")
	}
	check(t, os.Rename(target, filepath.Join(s.home, "occupied")))
	pending, e := s.readCatalog()
	check(t, e)
	put(t, s.statePath(), state+" ")
	if err = s.persist(pending); err == nil || err.Error() != "stale" {
		t.Fatal("overwrote concurrent batch", err)
	}
	if dest, e := os.Readlink(filepath.Join(s.home, ".codex", "skills", r.Name)); e != nil || dest != old {
		t.Fatal("failed to restore link", dest, e)
	}
	put(t, s.statePath(), state)
	check(t, s.Start())
	for range 2 {
		s = New(s.home, endpoint, nil)
		after, e := s.load()
		check(t, e)
		if after.Schema != 5 || !after.Plugins[0].Enabled || after.Data[r.ID].Baseline != baseline || after.Data[r.ID].BundleDigest != baseline || after.Written[key(r.ID, "codex")].ID != r.ID || after.Written[key(r.ID, "claude")].ID != "" {
			t.Fatal("migration lost ownership or baseline")
		}
		for _, c := range clients {
			want := target
			if c == "claude" {
				want = external
			}
			dest, e := os.Readlink(filepath.Join(s.home, "."+c, "skills", r.Name))
			if e != nil || dest != want {
				t.Fatal(dest, e)
			}
		}
		if readFile(t, filepath.Join(target, "SKILL.md")) != original+" local" || readFile(t, filepath.Join(target, "scripts", "run")) != "local" {
			t.Fatal("lost external changes")
		}
	}
	for prefix, want := range map[string]string{"plugins": string(raw), "plugin-state": state} {
		paths, e := filepath.Glob(filepath.Join(s.home, ".portico", "backups", prefix+"-v4-*.json"))
		check(t, e)
		if len(paths) != 1 || readFile(t, paths[0]) != want {
			t.Fatal("missing backup", prefix)
		}
	}
}

func TestScanRegisterAndRenameInPlace(t *testing.T) {
	root := t.TempDir()
	s := New(t.TempDir(), endpoint, nil)
	put(t, filepath.Join(root, "skills", "common", "SKILL.md"), skill("common").Source)
	v, err := s.Preview(t.Context(), Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	cat, err := s.Apply(t.Context(), v.Token, "Demo", nil)
	check(t, err)
	id := cat.Focus
	dir, err := s.shared().Directory(id)
	check(t, err)
	index := readFile(t, s.path())
	file := filepath.Join(dir, "report", "SKILL.md")
	put(t, file, skill("report").Source)
	put(t, filepath.Join(dir, "bad", "SKILL.md"), skill("other").Source)
	check(t, os.Symlink(root, filepath.Join(dir, "external")))
	if _, err = s.Save(id, "", skill("report")); err == nil || !strings.Contains(err.Error(), "skill_path_conflict") {
		t.Fatal("adopted unmanaged content", err)
	}
	if _, err = s.Remove(id, "", ""); err == nil || err.Error() != "unregistered_skills" {
		t.Fatal(err)
	}
	scan, err := s.ScanLocalSkills(id)
	check(t, err)
	if len(scan.Items) != 3 || scan.Items[0].Issue != "skill_name_mismatch" || scan.Items[1].Issue == "" || scan.Items[2].Issue != "" {
		t.Fatal(scan)
	}
	put(t, filepath.Join(dir, "report", "extra"), "kept")
	if _, err = s.RegisterLocalSkills(id, scan.Token); err == nil || readFile(t, s.path()) != index {
		t.Fatal("accepted stale scan")
	}
	put(t, filepath.Join(dir, "COMMON", "SKILL.md"), skill("COMMON").Source)
	scan, err = s.ScanLocalSkills(id)
	check(t, err)
	if _, err = s.RegisterLocalSkills(id, scan.Token); err == nil || readFile(t, s.path()) != index {
		t.Fatal("accepted colliding directory")
	}
	check(t, os.Rename(filepath.Join(dir, "COMMON"), filepath.Join(s.home, "duplicate")))
	scan, err = s.ScanLocalSkills(id)
	check(t, err)
	before, err := os.Stat(file)
	check(t, err)
	cat, err = s.RegisterLocalSkills(id, scan.Token)
	check(t, err)
	after, err := os.Stat(file)
	check(t, err)
	if !os.SameFile(before, after) || len(cat.Plugins[0].Resources) != 2 {
		t.Fatal("rewrote files or registered invalid resources")
	}
	r := cat.Plugins[0].Resources[1]
	if r.Origin != "personal" || r.Name != "report" || r.Selected || r.Written.Any() || len(r.Files) != 2 {
		t.Fatal(r)
	}
	if _, err = s.RegisterLocalSkills(id, scan.Token); err == nil {
		t.Fatal("reused stale scan")
	}
	draft, err := s.Draft(id, r.ID)
	check(t, err)
	draft.Source = skill("bad").Source
	if _, err = s.Save(id, "", draft); err == nil || readFile(t, file) != skill("report").Source {
		t.Fatal("renamed over occupied entry")
	}
	draft.Source = skill("renamed").Source
	cat, err = s.Save(id, "", draft)
	check(t, err)
	if _, err = os.Stat(file); !os.IsNotExist(err) || cat.Plugins[0].item(r.ID).Name != "renamed" || readFile(t, filepath.Join(dir, "renamed", "extra")) != "kept" {
		t.Fatal("rename changed identity or lost files")
	}
}

func TestOccupiedUpstreamAdditionStopsWholeUpdate(t *testing.T) {
	root := t.TempDir()
	s := New(t.TempDir(), endpoint, nil)
	source := func(name string) string { return filepath.Join(root, "skills", name, "SKILL.md") }
	put(t, source("before"), skill("before").Source)
	put(t, source("retired"), skill("retired").Source)
	v, err := s.Preview(t.Context(), Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	cat, err := s.Apply(t.Context(), v.Token, "Demo", map[string]bool{"skill/retired": true})
	check(t, err)
	id := cat.Focus
	dir, err := s.shared().Directory(id)
	check(t, err)
	index := readFile(t, s.path())
	put(t, source("before"), skill("before").Source+" new")
	put(t, source("later"), skill("later").Source)
	check(t, os.Remove(source("retired")))
	v, err = s.Preview(t.Context(), Import{UpdateID: id})
	check(t, err)
	put(t, filepath.Join(dir, "later"), "occupied")
	if _, err = s.Apply(t.Context(), v.Token, "", nil); err == nil || !strings.Contains(err.Error(), "skill_path_conflict") {
		t.Fatal(err)
	}
	v, err = s.Preview(t.Context(), Import{UpdateID: id})
	check(t, err)
	if v.Plugin.Resources[1].Change != "nameConflict" {
		t.Fatal(v.Plugin.Resources)
	}
	if readFile(t, s.path()) != index || readFile(t, filepath.Join(dir, "later")) != "occupied" || readFile(t, filepath.Join(dir, "before", "SKILL.md")) != skill("before").Source {
		t.Fatal("partial update")
	}
	for _, c := range clients {
		if readFile(t, filepath.Join(s.home, "."+c, "skills", "retired", "SKILL.md")) != skill("retired").Source {
			t.Fatal("removed active skill")
		}
	}
}
