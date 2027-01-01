package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
)

func exported(t *testing.T, s *Service) json.RawMessage {
	t.Helper()
	raw, err := s.ExportSync()
	check(t, err)
	return raw
}

func TestSyncKeepsPluginOwnershipAndActualSkillFiles(t *testing.T) {
	src, dst := New(t.TempDir(), endpoint, nil), New(t.TempDir(), endpoint, nil)
	root := t.TempDir()
	for _, name := range []string{"common", "report"} {
		put(t, filepath.Join(root, "skills", name, "SKILL.md"), skill(name).Source)
	}
	v, err := src.Preview(t.Context(), Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	cat, err := src.Apply(t.Context(), v.Token, "Demo", map[string]bool{"skill/report": true})
	check(t, err)
	pid := cat.Focus
	_, err = src.Save(pid, "", skill("mine"))
	check(t, err)
	_, err = src.Switch(pid, "", false)
	check(t, err)
	_, err = src.Switch(pid, "", true)
	check(t, err)
	dir, err := src.shared().Directory(pid)
	check(t, err)
	edited := skill("report").Source + "\nSee ../common/SKILL.md"
	put(t, filepath.Join(dir, "report", "SKILL.md"), edited)
	put(t, filepath.Join(dir, "unregistered", "SKILL.md"), "internal-only")
	check(t, src.Instructions(d.Instructions{Text: "Claude rule", Clients: d.Clients{Claude: true}}))
	check(t, src.Instructions(d.Instructions{Text: "Codex rule", Clients: d.Clients{Codex: true}}))
	raw := exported(t, src)
	if bytes.Contains(raw, []byte("unregistered")) || bytes.Contains(raw, []byte("Written")) {
		t.Fatal("included local files or receipts")
	}
	empty := exported(t, dst)
	info, err := dst.InspectSync(raw, true)
	check(t, err)
	if len(info.Conflicts) != 0 || !slices.Equal(info.LocalSources, []string{"Demo"}) {
		t.Fatal(info)
	}
	check(t, dst.RestoreSync(raw, empty, func() error { return nil }))
	dst = New(dst.home, endpoint, nil)
	check(t, dst.Start())
	if !bytes.Equal(exported(t, dst), raw) {
		t.Fatal("round trip lost settings")
	}
	dir, err = dst.shared().Directory(pid)
	check(t, err)
	if readFile(t, filepath.Join(dir, "report", "SKILL.md")) != edited {
		t.Fatal("lost local edits")
	}
	for _, c := range clients {
		link := filepath.Join(dst.home, "."+c, "skills", "report")
		if path, err := os.Readlink(link); err != nil || path != filepath.Join(dir, "report") {
			t.Fatal("local link not rebuilt")
		}
		if _, err = os.Lstat(filepath.Join(filepath.Dir(link), "common")); !os.IsNotExist(err) {
			t.Fatal("reference enabled another skill")
		}
	}
	for c, base := range map[string]string{"claude": "CLAUDE.md", "codex": "AGENTS.md"} {
		want := map[string]string{"claude": "Claude rule", "codex": "Codex rule"}[c]
		if !strings.Contains(readFile(t, filepath.Join(dst.home, "."+c, base)), want) {
			t.Fatal("per-client instructions lost")
		}
	}
	review, err := dst.ReviewRemoval(pid)
	check(t, err)
	if !slices.Equal(review.Personal, []string{"mine"}) {
		t.Fatal("personal ownership lost")
	}
	info, err = dst.InspectSync(empty, true)
	check(t, err)
	if !slices.Contains(info.Conflicts, "Demo / mine") {
		t.Fatal("personal skill removal was not blocked")
	}
	put(t, filepath.Join(dir, "report", "SKILL.md"), edited+" newer")
	if err = dst.RestoreSync(raw, raw, func() error { t.Fatal("stale commit"); return nil }); err == nil || err.Error() != "sync_stale" {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, "report", "SKILL.md")) != edited+" newer" {
		t.Fatal("newer edit overwritten")
	}
}

func TestSyncReassignsServerIDsAndKeepsOverrides(t *testing.T) {
	src, dst := New(t.TempDir(), endpoint, nil), New(t.TempDir(), endpoint, nil)
	pid, rid, _ := importForSettings(t, src, `{"tools":{"command":"npx","args":["base"]}}`)
	in, err := src.ServerSettings(pid, rid)
	check(t, err)
	in.Local = ServerOverride{ArgsMode: "append", Args: []string{"--custom"}, Timeout: 60}
	_, err = src.SaveSettings(pid, rid, in)
	check(t, err)
	auth := server("auth")
	auth.Server.AuthType = m.AuthTypeOAuth
	cat, err := src.Save("", "Auth", auth)
	check(t, err)
	id := cat.Plugins[1].Resources[0].ID
	store := setupOAuth(t, dst)
	for _, sid := range []int64{-1, -2} {
		check(t, store.SaveOAuthCredential(t.Context(), m.OAuthCredential{ServerID: sid, AccessToken: "private"}))
	}
	syncToTarget := func() *library {
		t.Helper()
		check(t, dst.RestoreSync(exported(t, src), exported(t, dst), func() error { return nil }))
		st, err := dst.load()
		check(t, err)
		return st
	}
	st := syncToTarget()
	if got := st.Data[rid].effectiveServer(); !slices.Equal(got.Args, []string{"base", "--custom"}) || got.TimeoutSec != 60 {
		t.Fatal("MCP overrides lost")
	}
	sid := st.Data[id].Server.ID
	if sid >= -2 {
		t.Fatal("reused unrelated OAuth identity")
	}
	check(t, store.SaveOAuthCredential(t.Context(), m.OAuthCredential{ServerID: sid, AccessToken: "local"}))
	if syncToTarget().Data[id].Server.ID != sid {
		t.Fatal("lost identity despite matching server")
	}
	auth.ResourceID = id
	auth.Server.URL = "https://changed.example/mcp"
	_, err = src.Save(cat.Focus, "", auth)
	check(t, err)
	if syncToTarget().Data[id].Server.ID == sid {
		t.Fatal("OAuth identity reused across endpoints")
	}
}

func TestSyncRejectsUnsafeSkillPathsAndOccupiedDirectories(t *testing.T) {
	src, dst := New(t.TempDir(), endpoint, nil), New(t.TempDir(), endpoint, nil)
	cat, err := src.Save("", "Demo", skill("writer"))
	check(t, err)
	raw := exported(t, src)
	before := exported(t, dst)
	for _, path := range []string{"../escape", "/tmp/escape", "docs\\escape", "a/.git/x", "skill.md", "SKILL.md/sub"} {
		var doc syncCatalog
		check(t, json.Unmarshal(raw, &doc))
		doc.Plugins[0].Resources[0].Bundle[path] = d.File{Data: []byte("invalid")}
		bad, err := json.Marshal(doc)
		check(t, err)
		if _, err = dst.InspectSync(bad, true); !errors.Is(err, errSyncCatalog) {
			t.Fatalf("accepted path %s: %v", path, err)
		}
	}
	occupied, err := dst.shared().Path(cat.Focus, "WRITER")
	check(t, err)
	put(t, filepath.Join(occupied, "personal"), "kept")
	info, err := dst.InspectSync(raw, true)
	check(t, err)
	if len(info.Conflicts) == 0 {
		t.Fatal("no collision reported")
	}
	if err = dst.RestoreSync(raw, before, func() error { t.Fatal("commit despite collision"); return nil }); !errors.Is(err, errSyncConflict) {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(occupied, "personal")) != "kept" || !bytes.Equal(before, exported(t, dst)) {
		t.Fatal("conflict changed files")
	}
}
