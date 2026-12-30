package plugins

import (
	"os"
	"path/filepath"
	d "portico/internal/skills/domain"
	"strings"
	"testing"
)

func TestV1ReadOnlyUpgrade(t *testing.T) {
	home := t.TempDir()
	s := New(home, endpoint, nil)
	old := `{"Schema":1,"Next":-1,"Plugins":[{"id":"old","name":"old","kind":"custom","enabled":{"claude":false},"resources":[{"kind":"skill","name":"weekly","id":"w","selected":{"claude":true},"requires":["tapd"]}]}],"Data":{"w":{}},"Written":{},"Instructions":{"text":"hello","clients":{"codex":true}}}`
	put(t, s.path(), old)
	put(t, s.path()+".tmp", "{")
	cfg := filepath.Join(home, ".codex", "config.toml")
	put(t, cfg, "[mcp_servers.tapd]\nenabled=false\n")
	for range 2 {
		check(t, s.Start())
		st, err := s.load()
		check(t, err)
		p := st.find("old")
		if p.Enabled || p.item("w").Pending == nil || !p.item("w").Pending.Claude || st.Sections["codex"] != "hello" || st.Sections["claude"] != "" || readFile(t, s.path()) != old || !strings.Contains(readFile(t, cfg), "enabled=false") {
			t.Fatal("upgrade changed intent")
		}
	}
	put(t, s.path(), "{")
	if s.Start() == nil || readFile(t, s.path()) != "{" {
		t.Fatal("corrupt catalog overwritten")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Fatal("unexpected delivery")
	}
}

func TestSelectedSections(t *testing.T) {
	home := t.TempDir()
	s := New(home, endpoint, nil)
	a, b := filepath.Join(home, ".claude", "CLAUDE.md"), filepath.Join(home, ".codex", "AGENTS.md")
	put(t, a, "personal")
	check(t, s.Instructions(d.Instructions{Clients: both, Text: "one"}))
	before := readFile(t, b)
	check(t, New(home, endpoint, nil).Instructions(d.Instructions{Clients: d.Clients{Claude: true}, Text: "two"}))
	if !strings.Contains(readFile(t, a), "personal") || !strings.Contains(readFile(t, a), "two") || before != readFile(t, b) {
		t.Fatal("unselected client changed")
	}
	check(t, s.IndependentGateway("claude", true))
	check(t, s.IndependentGateway("claude", false))
	if !strings.Contains(readFile(t, a), "two") {
		t.Fatal("injection changed instructions")
	}
	put(t, b, "modified")
	saved := readFile(t, a)
	if s.Instructions(d.Instructions{Clients: both, Text: "three"}) == nil || saved != readFile(t, a) || readFile(t, b) != "modified" {
		t.Fatal("conflict rollback")
	}
}

func TestSkillRoundTripPreview(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	v := skill("report")
	v.Assets = map[string]string{"references/help.md": "YWJj", "bin/run": "eA=="}
	v.Executable = []string{"bin/run"}
	status, err := s.CheckDraft("", v)
	check(t, err)
	if len(status) != 0 {
		t.Fatal(status)
	}
	if _, e := os.Stat(s.path()); !os.IsNotExist(e) {
		t.Fatal("preview wrote data")
	}
	cat, err := s.Save("", "", v)
	check(t, err)
	id := cat.Plugins[0].Resources[0].ID
	v, err = s.Draft(cat.Focus, id)
	check(t, err)
	doc, err := Convert(Document{Raw: v.Source}, true)
	check(t, err)
	doc.Body = "edited"
	doc, err = Convert(doc, false)
	check(t, err)
	v.Source = doc.Raw
	_, err = s.Save(cat.Focus, "", v)
	check(t, err)
	got, err := New(s.home, endpoint, nil).Draft(cat.Focus, id)
	check(t, err)
	v.BaseDigest = got.BaseDigest
	if hash(got) != hash(v) || !strings.Contains(got.Source, "requires: [hidden]") {
		t.Fatal("round trip")
	}
	_, err = Convert(Document{Raw: "---\nname: [secret\n---\nbody"}, true)
	if err == nil || !strings.Contains(err.Error(), "SKILL.md:") || strings.Contains(err.Error(), "secret") {
		t.Fatal("missing location")
	}
}

func TestRenameRejectedPreservesCatalog(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	a, e := s.Save("", "one", skill("one"))
	check(t, e)
	_, e = s.Save("", "two", server("two"))
	check(t, e)
	before := readFile(t, s.path())
	for _, name := range []string{" ", "  TWO  "} {
		if _, err := s.Rename(a.Focus, name); err == nil || readFile(t, s.path()) != before {
			t.Fatal("unexpected rename")
		}
	}
}

func TestPausedEditsAndEmptySelection(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	cat, e := s.Save("", "demo", server("tapd"))
	check(t, e)
	id, rid := cat.Focus, cat.Plugins[0].Resources[0].ID
	for range 2 {
		_, e = s.Switch(id, "", false)
		check(t, e)
	}
	if _, e = s.Switch(id, rid, true); e == nil {
		t.Fatal("row reactivated paused client")
	}
	v := skill("analysis")
	v.Selected = true // 模拟插件暂停后旧表单仍请求启用新技能。
	_, e = s.Save(id, "", v)
	check(t, e)
	edit, e := s.Draft(id, rid)
	check(t, e)
	edit.Server.URL = "https://example.org/new"
	_, e = s.Save(id, "", edit)
	check(t, e)
	s = New(s.home, endpoint, nil)
	cat, e = s.List()
	check(t, e)
	p := cat.Plugins[0]
	if p.Enabled || !p.Resources[0].Selected || p.Resources[1].Selected || p.Resources[0].Written.Any() || p.Resources[1].Written.Any() {
		t.Fatal("paused intent lost")
	}
	cat, e = s.Switch(id, "", true)
	check(t, e)
	if cat.Plugins[0].Resources[1].Written.Any() {
		t.Fatal("unselected write")
	}
	_, e = s.Switch(id, rid, false)
	check(t, e)
	if _, e = s.Switch(id, "", true); e != nil {
		t.Fatal("restored empty")
	}
	cat, e = s.Switch(id, p.Resources[1].ID, true)
	check(t, e)
	if !cat.Plugins[0].Resources[1].Written.Claude || !cat.Plugins[0].Enabled || !cat.Plugins[0].Resources[1].Written.Codex {
		t.Fatal("first selection")
	}
}

func TestReadOnlyClientRetry(t *testing.T) {
	home := t.TempDir()
	s := New(home, endpoint, nil)
	loc := filepath.Join(home, ".codex", "skills")
	check(t, os.MkdirAll(loc, 0700))
	check(t, os.Chmod(loc, 0500))
	defer os.Chmod(loc, 0700)
	cat, e := s.Save("", "", skill("bug"))
	check(t, e)
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	id, rid := cat.Focus, cat.Plugins[0].Resources[0].ID
	other := filepath.Join(home, ".claude", "skills", "bug", "SKILL.md")
	old, e := os.Stat(other)
	check(t, e)
	s = New(home, endpoint, nil)
	cat, e = s.List()
	check(t, e)
	r := cat.Plugins[0].Resources[0]
	if r.Issues["codex"] != "permission" || r.Written.Codex || !r.Written.Claude || !r.Selected {
		t.Fatal("missing receipt", r.Issues)
	}
	check(t, os.Chmod(loc, 0700))
	path := filepath.Join(loc, "bug", "SKILL.md")
	put(t, path, "external")
	cat, e = s.Retry(id, rid, "codex")
	check(t, e)
	if readFile(t, path) != "external" || cat.Plugins[0].Resources[0].Status["codex"] != "conflict" {
		t.Fatal("overwrote conflict")
	}
	check(t, os.Rename(filepath.Dir(path), filepath.Join(loc, "mine")))
	for range 2 {
		cat, e = s.Retry(id, rid, "codex")
		check(t, e)
	}
	current, e := os.Stat(other)
	check(t, e)
	if !os.SameFile(old, current) || !cat.Plugins[0].Resources[0].Written.Codex || cat.Plugins[0].Resources[0].Issues["codex"] != "" {
		t.Fatal("invalid retry")
	}
}

func TestConfigPaths(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "docs", "SKILL.md"), skill("docs").Source)
	path := filepath.Join(root, "team.yaml")
	s := New(t.TempDir(), endpoint, nil)
	in := Import{Source: d.Input{Kind: "config", Location: path}}
	for _, raw := range []string{
		"name: Team\nversion: v1\nskills: [docs]",
		`{"name":"Team","version":"v1","skills":["docs"]}`,
	} {
		put(t, path, raw)
		v, e := s.Preview(t.Context(), in)
		check(t, e)
		if v.Plugin.Name != "Team" || v.Plugin.Version != "v1" || v.Plugin.Resources[0].Name != "docs" {
			t.Fatal("missing skill")
		}
	}
	for _, raw := range []string{
		"name: ''\nskills: [docs]", "name: X\nskills: [../docs]", "name: X\nskills: [missing]",
		"name: X\nname: Y\nskills: [docs]", `{"name":"X","mcpServers":{"docs":{"url":"https://a"},"docs":{"url":"https://b"}}}`,
		"name: X\nmcpServers:\n  bad:\n    url: fake",
	} {
		put(t, path, raw)
		if _, e := s.Preview(t.Context(), in); e == nil {
			t.Error("invalid config accepted", raw)
		}
	}
	if _, e := os.Stat(s.path()); !os.IsNotExist(e) {
		t.Fatal("preview saved catalog")
	}
}

func TestRootsAndFileIdentity(t *testing.T) {
	a := d.Input{Kind: "github", Location: "git@github.com:figma/mcp-server-guide.git", Branch: "release"}
	b := d.Input{Kind: "github", Location: "https://github.com/Figma/mcp-server-guide", Branch: "main"}
	if !sameRoot(a, b) || !trusted(a, "Figma") || trusted(a, "unknown") {
		t.Fatal("origin")
	}
	b.Subdir = "x"
	if sameRoot(a, b) || trusted(b, "Figma") {
		t.Fatal("subdir")
	}
	s := New(t.TempDir(), endpoint, nil)
	root := t.TempDir()
	path := filepath.Join(root, "a.yaml")
	put(t, path, "name: docs\nmcpServers:\n  docs:\n    url: https://example.org")
	in := Import{Source: d.Input{Kind: "config", Location: path}}
	v, e := s.Preview(t.Context(), in)
	check(t, e)
	cat, e := s.Apply(t.Context(), v.Token, "", nil)
	check(t, e)
	v, e = s.Preview(t.Context(), in)
	check(t, e)
	if !v.Update || v.Plugin.ID != cat.Focus {
		t.Fatal("file identity")
	}
	in.Source.Location = filepath.Join(root, "b.yaml")
	check(t, os.Rename(path, in.Source.Location))
	v, e = s.Preview(t.Context(), in)
	check(t, e)
	if v.Update {
		t.Fatal("moved file merged")
	}
}

func TestUnifiedGatewayProtectsIndependentKeys(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	path := filepath.Join(s.home, ".codex", "config.toml")
	old := "[mcp_servers.docs]\nenabled=false\nurl='https://example.org'\n"
	put(t, path, old)
	for _, c := range clients {
		check(t, s.IndependentGateway(c, true))
	}
	before := readFile(t, path)
	in := Import{Source: d.Input{Kind: "manual"}, Items: []Draft{server("docs"), skill("report")}}
	v, e := s.Preview(t.Context(), in)
	check(t, e)
	if v.Plugin.Resources[0].Status["codex"] != "conflict" || readFile(t, path) != before {
		t.Fatal("preview")
	}
	cat, e := s.Apply(t.Context(), v.Token, "custom", map[string]bool{"skill/report": true})
	check(t, e)
	id, rid := cat.Focus, cat.Plugins[0].Resources[0].ID
	if cat.Plugins[0].Resources[0].Selected || cat.Plugins[0].Resources[1].Written != both {
		t.Fatal("choice")
	}
	for _, on := range []bool{true, false, true} {
		cat, e = New(s.home, endpoint, nil).Switch(id, rid, on)
		check(t, e)
		if readFile(t, path) != before || !strings.Contains(before, old) || strings.Contains(before, "Binding") || cat.Plugins[0].Resources[0].Selected != on {
			t.Fatal("modified external key")
		}
	}
}

func TestStaleTargetsAndWholeSkillConflict(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	s := New(home, endpoint, nil)
	src := filepath.Join(root, "skills", "docs")
	put(t, filepath.Join(src, "SKILL.md"), skill("docs").Source)
	put(t, filepath.Join(src, "templates", "a"), "a1")
	put(t, filepath.Join(src, "templates", "b"), "b1")
	ctx := t.Context()
	v, e := s.Preview(ctx, Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, e)
	cat, e := s.Apply(ctx, v.Token, "", map[string]bool{"skill/docs": true})
	check(t, e)
	id := cat.Focus
	in := Import{UpdateID: id}
	put(t, filepath.Join(src, "templates", "a"), "a2")
	put(t, filepath.Join(src, "templates", "b"), "b2")
	target := filepath.Join(home, ".claude", "skills", "docs", "templates")
	for _, change := range []string{"selection", "client", "library", "source"} {
		v, e = s.Preview(ctx, in)
		check(t, e)
		switch change {
		case "client":
			put(t, filepath.Join(target, "a"), "mine")
		case "selection":
			_, e = s.Switch(id, "", false)
			check(t, e)
			_, e = s.Switch(id, "", true)
			check(t, e)
			check(t, s.IndependentGateway("codex", true))
		case "library":
			st, e := s.load()
			check(t, e)
			rid := st.find(id).Resources[0].ID
			draft, err := s.Draft(id, rid)
			check(t, err)
			draft.Source = skill("docs").Source + " local"
			_, err = s.Save(id, "", draft)
			check(t, err)
		case "source":
			put(t, filepath.Join(src, "SKILL.md"), skill("docs").Source+" remote")
		}
		before := readFile(t, s.path())
		if _, e = s.Apply(ctx, v.Token, "", nil); e == nil || readFile(t, s.path()) != before || readFile(t, filepath.Join(target, "b")) != "b1" {
			t.Fatal("accepted stale", change)
		}
	}
	v, e = s.Preview(ctx, in)
	check(t, e)
	if v.Plugin.Resources[0].Change != "changedConflict" {
		t.Fatal("missing merge warning")
	}
	cat, e = s.Apply(ctx, v.Token, "", nil)
	check(t, e)
	if readFile(t, filepath.Join(target, "a")) != "mine" || readFile(t, filepath.Join(target, "b")) != "b1" {
		t.Fatal("mixed update")
	}
	body, e := s.Inspect(id, cat.Plugins[0].Resources[0].ID)
	check(t, e)
	if !strings.HasSuffix(body, " local") {
		t.Fatal("lost local source")
	}
	_, e = s.Switch(id, "", false)
	check(t, e)
	if _, e = os.Stat(filepath.Join(home, ".codex", "skills", "docs")); !os.IsNotExist(e) {
		t.Fatal("paused copy")
	}
	s = New(home, endpoint, nil)
	_, e = s.Switch(id, "", true)
	check(t, e)
	if readFile(t, filepath.Join(home, ".codex", "skills", "docs", "templates", "b")) != "b1" {
		t.Fatal("wrong restored version")
	}
	_, e = s.Remove(id, "", "")
	check(t, e)
	if readFile(t, filepath.Join(target, "a")) != "mine" {
		t.Fatal("adopted user file")
	}
}

func TestRemoveResumeAfterRestart(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	cat, e := s.Save("", "tapd", skill("tapd"))
	check(t, e)
	id, rid := cat.Focus, cat.Plugins[0].Resources[0].ID
	_, e = s.Save(id, "", skill("defect"))
	check(t, e)
	path := filepath.Join(s.home, ".codex", "skills")
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	check(t, os.Chmod(path, 0500))
	defer os.Chmod(path, 0700)
	cat, e = s.Remove(id, rid, "")
	check(t, e)
	if cat.Plugins[0].Removing == nil || len(cat.Notices) == 0 {
		t.Fatal("lost incomplete deletion")
	}
	check(t, os.Chmod(path, 0700))
	s = New(s.home, endpoint, nil)
	_, e = s.Retry(id, rid, "claude")
	if e == nil {
		t.Fatal("recreated withdrawn item")
	}
	cat, e = s.Remove(id, rid, "")
	check(t, e)
	if len(cat.Plugins[0].Resources) != 1 || cat.Plugins[0].Resources[0].Name != "defect" || cat.Plugins[0].Removing != nil {
		t.Fatal("wrong removal")
	}
	cat, e = s.Remove(id, cat.Plugins[0].Resources[0].ID, "")
	check(t, e)
	if len(cat.Plugins) != 0 {
		t.Fatal("empty plugin")
	}
}

func TestUninstallMigrateAndReinstall(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	s := New(home, endpoint, nil)
	put(t, filepath.Join(root, "skills", "prep", "SKILL.md"), skill("prep").Source)
	in := Import{Source: d.Input{Kind: "local", Location: root}}
	install := func() string {
		v, e := s.Preview(t.Context(), in)
		check(t, e)
		if v.Update {
			t.Fatal("merged with migrated local plugin")
		}
		cat, e := s.Apply(t.Context(), v.Token, "Notion", map[string]bool{"skill/prep": true})
		check(t, e)
		return cat.Focus
	}
	id := install()
	cat, e := s.Save(id, "", skill("minutes"))
	check(t, e)
	personal := cat.Plugins[0].Resources[1].ID
	_, e = s.Save("", "Notion（本地）", skill("other"))
	check(t, e)
	before := readFile(t, s.path())
	if _, e = s.Remove(id, "", ""); e == nil || readFile(t, s.path()) != before {
		t.Fatal("name collision changed state")
	}
	path := filepath.Join(home, ".codex", "skills")
	loc := filepath.Join(path, "minutes", "SKILL.md")
	original, e := os.Stat(loc)
	check(t, e)
	if os.Geteuid() != 0 {
		check(t, os.Chmod(path, 0500))
		defer os.Chmod(path, 0700)
		cat, e = s.Remove(id, "", "Personal")
		check(t, e)
		if len(cat.Plugins) != 2 || cat.Plugins[0].Removing == nil {
			t.Fatal("lost uninstall retry")
		}
		check(t, os.Chmod(path, 0700))
	}
	s = New(home, endpoint, nil)
	cat, e = s.Remove(id, "", "Personal")
	check(t, e)
	local := cat.Focus
	st, e := s.load()
	check(t, e)
	p := st.find(local)
	if local == id || p.Kind != "custom" || p.item(personal).Origin != "custom" || !p.item(personal).Selected || !p.Enabled || st.find(id) != nil {
		t.Fatal("lost ownership or pause")
	}
	_, e = s.Rename(local, "Mine")
	check(t, e)
	_, e = s.Save(local, "", server("docs"))
	check(t, e)
	_, e = s.Save(local, "", skill("draft"))
	check(t, e)
	if _, e = s.Draft(local, personal); e != nil {
		t.Fatal(e)
	}
	newID := install()
	if newID == id || newID == local {
		t.Fatal("reused id")
	}
	after, e := os.Stat(loc)
	check(t, e)
	if !os.SameFile(original, after) {
		t.Fatal("redistributed personal skill")
	}
	cat, e = s.Remove(newID, "", "")
	check(t, e)
	if len(cat.Plugins) != 2 {
		t.Fatal("unnecessary local plugin")
	}
}

func TestExistingReadOnlyInventory(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	put(t, filepath.Join(s.home, ".codex", "config.toml"), "[mcp_servers.external]\nenabled=false\nurl='https://example.org/?credential=secret'")
	put(t, filepath.Join(s.home, ".claude", "skills", "mine", "SKILL.md"), "personal secret")
	cat, e := s.Save("", "", skill("managed"))
	check(t, e)
	if len(cat.Existing) != 2 || cat.Existing[0].Name != "mine" || cat.Existing[1].Name != "external" {
		t.Fatal("inventory")
	}
}
