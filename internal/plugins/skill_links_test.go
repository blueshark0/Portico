package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	d "portico/internal/skills/domain"
)

func TestSharedSkillLinks(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	draft := skill("sample")
	draft.Assets = map[string]string{"assets/example": "aW5pdGlhbA=="}
	cat, err := s.Save("", "demo", draft)
	check(t, err)
	r := cat.Plugins[0].Resources[0]
	target := filepath.Join(s.home, ".portico", "plugins", cat.Focus, "skills", r.Name)
	file := filepath.Join(target, "assets", "example")
	original, err := os.Stat(file)
	check(t, err)
	for _, c := range clients {
		link := filepath.Join(s.home, "."+c, "skills", "sample")
		dst, e := os.Readlink(link)
		check(t, e)
		if dst != target {
			t.Fatal(dst)
		}
	}
	put(t, filepath.Join(s.home, ".claude", "skills", "sample", "assets", "example"), "my edit")
	if readFile(t, filepath.Join(s.home, ".codex", "skills", "sample", "assets", "example")) != "my edit" {
		t.Fatal("not shared")
	}
	for _, on := range []bool{false, true} {
		cat, err = s.Switch(cat.Focus, r.ID, on)
		check(t, err)
		info, e := os.Stat(file)
		check(t, e)
		if !os.SameFile(original, info) || readFile(t, file) != "my edit" {
			t.Fatal("toggle rewrote files")
		}
		for _, c := range clients {
			_, e = os.Lstat(filepath.Join(s.home, "."+c, "skills", "sample"))
			if on && e != nil || !on && !os.IsNotExist(e) {
				t.Fatal("unexpected link state", e)
			}
		}
	}
	link := filepath.Join(s.home, ".codex", "skills", "sample")
	check(t, os.Remove(link))
	external := t.TempDir()
	check(t, os.Symlink(external, link))
	cat, err = s.Switch(cat.Focus, r.ID, false)
	check(t, err)
	if dst, e := os.Readlink(link); e != nil || dst != external || cat.Plugins[0].Resources[0].Status["codex"] != "conflict" {
		t.Fatal("removed unrelated link")
	}
}

func TestSkillUpdateMatrix(t *testing.T) {
	root := t.TempDir()
	s := New(t.TempDir(), endpoint, nil)
	src := func(name string) string { return filepath.Join(root, "skills", name, "SKILL.md") }
	for _, name := range []string{"upgrade", "retire", "mine", "changed", "removed"} {
		put(t, src(name), skill(name).Source)
	}
	put(t, filepath.Join(filepath.Dir(src("upgrade")), "outdated"), "old")
	in := Import{Source: d.Input{Kind: "local", Location: root}}
	v, err := s.Preview(t.Context(), in)
	check(t, err)
	choices := map[string]bool{}
	for _, r := range v.Plugin.Resources {
		choices[r.ID] = true
	}
	cat, err := s.Apply(t.Context(), v.Token, "demo", choices)
	check(t, err)
	id := cat.Focus
	ids := map[string]string{}
	for _, r := range cat.Plugins[0].Resources {
		ids[r.Name] = r.ID
	}
	for _, name := range []string{"mine", "changed", "removed"} {
		draft, e := s.Draft(id, ids[name])
		check(t, e)
		draft.Source += " edited"
		if name == "removed" {
			draft.Selected = false
		}
		_, e = s.Save(id, "", draft)
		check(t, e)
	}
	for _, name := range []string{"personal", "duplicate"} {
		cat, err = s.Save(id, "", skill(name))
		check(t, err)
		ids[name] = cat.Plugins[0].Resources[len(cat.Plugins[0].Resources)-1].ID
	}
	for _, name := range []string{"upgrade", "changed", "duplicate", "fresh"} {
		put(t, src(name), skill(name).Source+" upstream")
	}
	for _, name := range []string{"retire", "removed"} {
		check(t, os.Remove(src(name)))
	}
	check(t, os.Remove(filepath.Join(filepath.Dir(src("upgrade")), "outdated")))
	before, e := s.load()
	check(t, e)
	want := map[string]string{"upgrade": "update", "retire": "remove", "mine": "same", "changed": "changedConflict", "removed": "removedConflict", "personal": "keep", "duplicate": "nameConflict", "fresh": "add"}
	v, err = s.Preview(t.Context(), Import{UpdateID: id})
	check(t, err)
	index := readFile(t, s.path())
	if _, err = s.Apply(t.Context(), v.Token, "", nil); err == nil || readFile(t, s.path()) != index {
		t.Fatal("accepted personal name conflict")
	}
	check(t, os.Remove(src("duplicate")))
	want["duplicate"] = "keep"
	for range 2 {
		s = New(s.home, endpoint, nil)
		v, e = s.Preview(t.Context(), Import{UpdateID: id})
		check(t, e)
		if len(v.Plugin.Resources) != len(want) {
			t.Fatal(v.Plugin.Resources)
		}
		for _, r := range v.Plugin.Resources {
			if r.Change != want[r.Name] || len(r.Diff) != 0 {
				t.Errorf("%s: %s, want %s", r.Name, r.Change, want[r.Name])
			}
		}
		cat, e = s.Apply(t.Context(), v.Token, "", nil)
		check(t, e)
		delete(want, "retire")
		want["upgrade"], want["fresh"] = "same", "same"
		after, e := s.load()
		check(t, e)
		p := after.find(id)
		if len(p.Resources) != 7 || p.item(ids["retire"]) != nil {
			t.Fatal("wrong resources")
		}
		for _, r := range p.Resources {
			body, e := s.Inspect(id, r.ID)
			check(t, e)
			expected := skill(r.Name).Source
			switch r.Name {
			case "fresh", "upgrade":
				expected += " upstream"
			case "changed", "removed", "mine":
				expected += " edited"
				if after.Data[r.ID].Baseline != before.Data[r.ID].Baseline || r.Origin != "source" {
					t.Fatal("lost baseline")
				}
			case "duplicate", "personal":
				if r.ID != ids[r.Name] || r.Origin != "personal" {
					t.Fatal("replaced personal skill")
				}
			}
			if body != expected || r.Selected != (r.Name != "fresh" && r.Name != "removed") {
				t.Error("wrong body or selection", r.Name)
			}
		}
		for _, c := range clients {
			for _, name := range []string{"retire", "fresh", "removed", "upgrade/outdated"} {
				if _, e := os.Lstat(filepath.Join(s.home, "."+c, "skills", name)); !os.IsNotExist(e) {
					t.Error("unexpected file", c, name)
				}
			}
		}
		if _, e := os.Lstat(filepath.Join(s.home, ".portico", "plugins", id, "skills", "retire")); !os.IsNotExist(e) {
			t.Fatal("orphaned directory")
		}
	}
}

func TestLastUpstreamSkillDeletion(t *testing.T) {
	root := t.TempDir()
	s := New(t.TempDir(), endpoint, nil)
	path := filepath.Join(root, "skills", "last", "SKILL.md")
	put(t, path, skill("last").Source)
	v, e := s.Preview(t.Context(), Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, e)
	cat, e := s.Apply(t.Context(), v.Token, "", map[string]bool{"skill/last": true})
	check(t, e)
	check(t, os.Remove(path))
	in := Import{UpdateID: cat.Focus}
	v, e = s.Preview(t.Context(), Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, e)
	if v.Plugin.Resources[0].Change != "remove" {
		t.Fatal("no deletion")
	}
	link := filepath.Join(s.home, ".codex", "skills", "last", "SKILL.md")
	put(t, link, "save this")
	if _, e = s.Apply(t.Context(), v.Token, "", nil); e == nil || e.Error() != "stale" {
		t.Fatal("stale deletion")
	}
	v, e = s.Preview(t.Context(), in)
	check(t, e)
	if v.Plugin.Resources[0].Change != "removedConflict" {
		t.Fatal("missing deletion conflict")
	}
	cat, e = s.Apply(t.Context(), v.Token, "", nil)
	check(t, e)
	if len(cat.Plugins[0].Resources) != 1 || readFile(t, link) != "save this" {
		t.Fatal("lost edited skill")
	}
}

func TestMigrateSkillCopies(t *testing.T) {
	for _, schema := range []int{2, 3} {
		for _, edited := range []bool{false, true} {
			s := New(t.TempDir(), endpoint, nil)
			b := d.Bundle{"SKILL.md": {Data: []byte(skill("sample").Source)}}
			v := payload{Bundle: b, Baseline: b.Digest()}
			if schema == 3 {
				check(t, os.MkdirAll(filepath.Dir(s.path()), 0700))
				digest, e := s.bundles().Save(b)
				check(t, e)
				v.Bundle, v.BundleDigest = nil, digest
			}
			r := Resource{ID: "rid", Name: "sample", Kind: "skill", Origin: "source", Selected: true}
			st := library{Schema: schema, Plugins: []Plugin{{ID: "p", Name: "demo", Kind: "third", Enabled: true, Resources: []Resource{r}}}, Data: map[string]payload{r.ID: v}, Written: map[string]receipt{}}
			for _, c := range clients {
				st.Written[key(r.ID, c)] = receipt{ID: r.ID, Key: c + "/sample", Digest: b.Digest()}
				body := skill("sample").Source
				if edited && c == "codex" {
					body += " edited"
				}
				put(t, filepath.Join(s.home, "."+c, "skills", "sample", "SKILL.md"), body)
			}
			raw, e := json.Marshal(st)
			check(t, e)
			put(t, s.path(), string(raw))
			pending, e := s.readCatalog()
			check(t, e)
			put(t, s.path(), string(raw)+" ")
			if e = s.persist(pending); e == nil || e.Error() != "stale" {
				t.Fatal(e)
			}
			for _, c := range clients {
				fi, e := os.Lstat(filepath.Join(s.home, "."+c, "skills", "sample"))
				if e != nil || !fi.IsDir() {
					t.Fatal("migration did not roll back")
				}
			}
			put(t, s.path(), string(raw))
			check(t, s.Start())
			index := readFile(t, s.path())
			check(t, New(s.home, endpoint, nil).Start())
			if !strings.Contains(index, `"Schema":5`) || index != readFile(t, s.path()) {
				t.Fatal("migration was not idempotent")
			}
			cat, e := s.List()
			check(t, e)
			for _, c := range clients {
				path := filepath.Join(s.home, "."+c, "skills", "sample")
				dst, e := os.Readlink(path)
				if c == "codex" && edited {
					if e == nil || readFile(t, filepath.Join(path, "SKILL.md")) != skill("sample").Source+" edited" || cat.Plugins[0].Resources[0].Status[c] != "conflict" {
						t.Fatal("replaced local changes")
					}
				} else if e != nil || dst != filepath.Join(s.home, ".portico", "plugins", "p", "skills", "sample") {
					t.Fatal("not migrated", dst, e)
				}
			}
		}
	}
}

func TestSkillEditDuringDraft(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	cat, e := s.Save("", "demo", skill("sample"))
	check(t, e)
	draft, e := s.Draft(cat.Focus, cat.Plugins[0].Resources[0].ID)
	check(t, e)
	path := filepath.Join(s.home, ".codex", "skills", "sample", "SKILL.md")
	put(t, path, draft.Source+" outside")
	before := readFile(t, s.path())
	draft.Source += " draft"
	if _, e = s.Save(cat.Focus, "", draft); e == nil {
		t.Fatal("overwrote changed skill")
	}
	if readFile(t, s.path()) != before || readFile(t, path) != skill("sample").Source+" outside" {
		t.Fatal("did not restore local edit")
	}
}
