package plugins

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

func legacyCatalogJSON(t *testing.T, s *Service, st *library, version int) string {
	t.Helper()
	old := *st
	old.Schema = version
	old.Data = maps.Clone(st.Data)
	for id, v := range old.Data {
		if v.BundleDigest != "" {
			b, err := s.bundle(v)
			check(t, err)
			v.Bundle, v.BundleDigest = b, ""
			old.Data[id] = v
		}
	}
	raw, err := json.Marshal(old)
	check(t, err)
	return string(raw)
}

func editStoredSkill(t *testing.T, s *Service, st *library, id, source string) {
	t.Helper()
	v := st.Data[id]
	b, err := s.bundle(v)
	check(t, err)
	b["SKILL.md"] = d.File{Data: []byte(source)}
	v.Bundle, v.BundleDigest = b, ""
	st.Data[id] = v
}

func TestMigrateEmbeddedSkills(t *testing.T) {
	src := New(t.TempDir(), endpoint, nil)
	draft := skill("report")
	draft.Assets = map[string]string{
		"bin/run":     "eA==",
		"empty":       "",
		"assets/demo": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("sample", 80000))),
	}
	if runtime.GOOS != "windows" {
		draft.Executable = []string{"bin/run"}
	}
	cat, err := src.Save("", "tools", draft)
	check(t, err)
	p := cat.Plugins[0]
	r := p.Resources[0]
	st, err := src.load()
	check(t, err)
	v := st.Data[r.ID]
	v.Baseline = "upstream"
	st.Data[r.ID] = v
	old := legacyCatalogJSON(t, src, st, 2)
	s := New(t.TempDir(), endpoint, nil)
	put(t, s.path(), old)
	check(t, s.Start())
	index := readFile(t, s.path())
	if len(index) >= 10000 || strings.Contains(index, `"Bundle":`) || !strings.Contains(index, `"Schema":3`) {
		t.Fatal("index still contains skill data")
	}
	dir := filepath.Join(s.home, ".portico", "plugins", "bundles", v.BundleDigest)
	if readFile(t, filepath.Join(dir, "SKILL.md")) != draft.Source || readFile(t, filepath.Join(dir, "bin", "run")) != "x" {
		t.Fatal("did not preserve original files")
	}
	backups, err := filepath.Glob(filepath.Join(s.home, ".portico", "backups", "plugins-v2-*.json"))
	check(t, err)
	if len(backups) != 1 || readFile(t, backups[0]) != old {
		t.Fatal("missing exact original backup")
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{
			backups[0]:                       0600,
			s.path():                         0600,
			dir:                              0700,
			filepath.Join(dir, "SKILL.md"):   0600,
			filepath.Join(dir, "bin", "run"): 0700,
		} {
			info, err := os.Stat(path)
			check(t, err)
			if info.Mode().Perm() != want {
				t.Fatalf("%s permissions = %v", path, info.Mode())
			}
		}
	}
	s = New(s.home, endpoint, nil)
	check(t, s.Start())
	got, err := s.load()
	check(t, err)
	if readFile(t, s.path()) != index || got.Data[r.ID].Bundle != nil || got.Data[r.ID].BundleDigest != v.BundleDigest ||
		got.Data[r.ID].Baseline != "upstream" || hash(got.Written) != hash(st.Written) {
		t.Fatal("restart changed index, baseline or client receipts")
	}
	for _, c := range clients {
		if _, err := os.Stat(filepath.Join(s.home, "."+c)); !os.IsNotExist(err) {
			t.Fatal("migration wrote to client")
		}
	}
	restored, err := s.Draft(p.ID, r.ID)
	check(t, err)
	draft.ResourceID = r.ID
	if hash(restored) != hash(draft) {
		t.Fatal("draft changed during migration")
	}
}

func TestInterruptedBundleMigration(t *testing.T) {
	src := New(t.TempDir(), endpoint, nil)
	_, err := src.Save("", "", skill("notes"))
	check(t, err)
	st, err := src.load()
	check(t, err)
	old := legacyCatalogJSON(t, src, st, 2)
	s := New(t.TempDir(), endpoint, nil)
	put(t, s.path(), old)
	for _, name := range []string{"backups", "plugins"} {
		block := filepath.Join(s.home, ".portico", name)
		put(t, block, "unrelated")
		if err := s.Start(); err == nil || readFile(t, s.path()) != old || readFile(t, block) != "unrelated" {
			t.Fatal("failed migration replaced catalog or unrelated file")
		}
		check(t, os.Rename(block, block+".saved"))
	}
	pending, err := s.load()
	check(t, err)
	external := old + "\n"
	put(t, s.path(), external)
	if err := s.persist(pending); err == nil || err.Error() != "stale" || readFile(t, s.path()) != external || pending.Schema != 2 {
		t.Fatal("overwrote a concurrent change or advanced a failed migration")
	}
	put(t, s.path(), old)
	check(t, s.Start())
	backups, err := filepath.Glob(filepath.Join(s.home, ".portico", "backups", "plugins-v2-*.json"))
	check(t, err)
	if len(backups) != 1 || readFile(t, backups[0]) != old || readFile(t, s.path()) == old {
		t.Fatal("retry did not reuse the original backup")
	}
}

func TestDamagedBundleIsIsolated(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	cat, err := s.Save("", "tools", skill("notes"))
	check(t, err)
	id := cat.Focus
	rid := cat.Plugins[0].Resources[0].ID
	cat, err = s.Save(id, "", server("docs"))
	check(t, err)
	mid := cat.Plugins[0].Resources[1].ID
	st, err := s.load()
	check(t, err)
	path := filepath.Join(s.home, ".portico", "plugins", "bundles", st.Data[rid].BundleDigest, "SKILL.md")
	put(t, path, "changed")
	check(t, New(s.home, endpoint, nil).Start())
	_, err = s.List()
	check(t, err)
	_, err = s.Rename(id, "renamed")
	check(t, err)
	_, err = s.Switch(id, mid, false)
	check(t, err)
	if _, err = s.Inspect(id, rid); !errors.Is(err, skills.ErrInvalidSnapshot) {
		t.Fatal("read modified skill")
	}
	if _, err = s.Draft(id, rid); !errors.Is(err, skills.ErrInvalidSnapshot) {
		t.Fatal("opened modified skill")
	}
	_, err = s.Switch(id, rid, false)
	check(t, err)
	cat, err = s.Switch(id, rid, true)
	check(t, err)
	for _, c := range clients {
		if cat.Plugins[0].Resources[0].Issues[c] != "invalid_skill_snapshot" {
			t.Fatal("missing invalid snapshot warning")
		}
		if _, err := os.Stat(filepath.Join(s.home, "."+c, "skills", "notes")); !os.IsNotExist(err) {
			t.Fatal("delivered corrupt skill")
		}
	}
	put(t, path, skill("notes").Source)
	cat, err = s.Retry(id, rid, "codex")
	check(t, err)
	if cat.Plugins[0].Resources[0].Written != (d.Clients{Codex: true}) {
		t.Fatal("failed to retry just one client")
	}
}

func TestSharedBundleLifetime(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	draft := skill("notes")
	draft.Selected = false
	first, err := s.Save("", "one", draft)
	check(t, err)
	rid := first.Plugins[0].Resources[0].ID
	second, err := s.Save("", "two", draft)
	check(t, err)
	st, err := s.load()
	check(t, err)
	root := filepath.Join(s.home, ".portico", "plugins", "bundles")
	entries, err := os.ReadDir(root)
	check(t, err)
	old := st.Data[rid].BundleDigest
	if len(entries) != 1 || entries[0].Name() != old {
		t.Fatal("identical skills were not deduplicated")
	}
	draft.ResourceID = rid
	draft.Source += " updated"
	_, err = s.Save(first.Focus, "", draft)
	check(t, err)
	body, err := s.Inspect(second.Focus, second.Plugins[1].Resources[0].ID)
	check(t, err)
	if body != skill("notes").Source {
		t.Fatal("editing one plugin changed the other")
	}
	_, err = s.Remove(second.Focus, "", "")
	check(t, err)
	if _, err := os.Stat(filepath.Join(root, old)); !os.IsNotExist(err) {
		t.Fatal("unreferenced skill retained")
	}
	draft.Source += " again"
	_, err = s.Save(first.Focus, "", draft)
	check(t, err)
	entries, err = os.ReadDir(root)
	check(t, err)
	if len(entries) != 1 {
		t.Fatal("replaced skill retained")
	}
	before := readFile(t, s.path())
	put(t, filepath.Join(root, entries[0].Name(), "SKILL.md"), "personal")
	if _, err := s.Save(first.Focus, "", draft); !errors.Is(err, skills.ErrInvalidSnapshot) || readFile(t, s.path()) != before {
		t.Fatal("reused corrupt directory")
	}
	_, err = s.Remove(first.Focus, "", "")
	check(t, err)
	if readFile(t, filepath.Join(root, entries[0].Name(), "SKILL.md")) != "personal" {
		t.Fatal("removed changed files")
	}
}

func TestBundleRecoveryKeepsUnrelatedFiles(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	_, err := s.Save("", "tools", server("docs"))
	check(t, err)
	root := filepath.Join(s.home, ".portico", "plugins", "bundles")
	orphan := d.Bundle{"SKILL.md": {Data: []byte(skill("notes").Source)}}
	digest, err := s.bundles().Save(orphan)
	check(t, err)
	put(t, filepath.Join(root, "other", "note"), "kept")
	index := readFile(t, s.path())
	put(t, s.path(), "{")
	if s.Start() == nil {
		t.Fatal("accepted corrupt index")
	}
	if _, err := os.Stat(filepath.Join(root, digest)); err != nil {
		t.Fatal("pruned despite invalid index")
	}
	put(t, s.path(), index)
	check(t, s.Start())
	if _, err := os.Stat(filepath.Join(root, digest)); !os.IsNotExist(err) || readFile(t, filepath.Join(root, "other", "note")) != "kept" {
		t.Fatal("unexpected recovery cleanup")
	}
}

func TestUnsafeBundlePaths(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	draft := skill("notes")
	draft.Selected = false
	cat, err := s.Save("", "", draft)
	check(t, err)
	st, err := s.load()
	check(t, err)
	rid := cat.Plugins[0].Resources[0].ID
	digest := st.Data[rid].BundleDigest
	index := readFile(t, s.path())
	for _, invalid := range []string{"", "../escape", strings.Repeat("z", 64)} {
		bad := strings.Replace(index, digest, invalid, 1)
		put(t, s.path(), bad)
		if s.Start() == nil || readFile(t, s.path()) != bad {
			t.Fatal("invalid bundle reference accepted or overwritten")
		}
	}
	put(t, s.path(), index)
	root := filepath.Join(s.home, ".portico", "plugins", "bundles")
	check(t, os.Rename(root, root+".saved"))
	if err := os.Symlink(root+".saved", root); err != nil {
		t.Skip(err)
	}
	if _, err = s.Inspect(cat.Focus, rid); !errors.Is(err, skills.ErrInvalidSnapshot) {
		t.Fatal("read through symlink")
	}
	draft.ResourceID = rid
	draft.Source += " edit"
	if _, err = s.Save(cat.Focus, "", draft); err == nil || readFile(t, s.path()) != index {
		t.Fatal("wrote through symlink")
	}
	_, err = s.Remove(cat.Focus, "", "")
	check(t, err)
	if readFile(t, filepath.Join(root+".saved", digest, "SKILL.md")) != skill("notes").Source {
		t.Fatal("pruned through symlink")
	}
}
