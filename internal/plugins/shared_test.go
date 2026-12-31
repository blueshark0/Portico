package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gateway "portico/internal/mcpgateway/application"
	infra "portico/internal/mcpgateway/infrastructure"
	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
)

func TestSQLiteOwnership(t *testing.T) {
	home := t.TempDir()
	db := "ownership_" + t.Name()
	check(t, storage.OpenConnection(storage.ConnectionConfig{Name: db, Driver: "sqlite", DSN: storage.SQLiteDSN(filepath.Join(home, "app.db"))}))
	defer storage.CloseConnection(db)
	store := infra.NewSQLiteStoreWithDBName(db)
	check(t, store.EnsureSchema())
	agg := gateway.NewAggregator(store, gateway.AggregatorOptions{})
	defer agg.Close(context.Background())
	legacy := gateway.NewService(store, agg, nil)
	for _, name := range []string{"tapd", "docs", "edited"} {
		srv := server(name).Server
		srv.Enabled = name != "docs"
		_, e := legacy.Save(t.Context(), *srv)
		check(t, e)
	}
	path := filepath.Join(home, ".codex", "config.toml")
	old := "[mcp_servers.tapd]\nenabled=false\nurl='https://outside.test'\n"
	put(t, path, old)
	fresh := func() *Service { s := New(home, endpoint, agg); s.Legacy = legacy; return s }
	s := fresh()
	put(t, s.path()+".tmp", "{")
	cat, e := s.List()
	check(t, e)
	if len(cat.Plugins) != 3 || len(cat.Existing) != 1 || !cat.Plugins[0].Resources[0].Selected || cat.Plugins[1].Resources[0].Selected {
		t.Fatal("wrong ownership")
	}
	original := readFile(t, s.path())
	if strings.Contains(original, "secret") {
		t.Fatal("credential copied")
	}
	for range 2 {
		check(t, fresh().Start())
		if readFile(t, s.path()) != original {
			t.Fatal("duplicated migration")
		}
	}
	p := cat.Plugins[0]
	_, e = s.Switch(p.ID, p.Resources[0].ID, false)
	check(t, e)
	rows, e := legacy.List(t.Context())
	check(t, e)
	if len(rows) != 3 || rows[0].Enabled || rows[0].ID != p.Resources[0].LegacyID || rows[0].Headers["X-Account"] != "secret" {
		t.Fatal("lost legacy identity")
	}
	draft, e := s.Draft(p.ID, p.Resources[0].ID)
	check(t, e)
	draft.Server.URL = "https://updated.test"
	_, e = s.Save(p.ID, "", draft)
	check(t, e)
	draft, e = fresh().Draft(p.ID, p.Resources[0].ID)
	check(t, e)
	if draft.Server.URL != "https://updated.test" || draft.Server.ID != rows[0].ID {
		t.Fatal("legacy edit")
	}
	rows[2].URL = "https://changed.test"
	_, e = legacy.Save(t.Context(), rows[2])
	check(t, e)
	p = cat.Plugins[2]
	if _, e = fresh().Switch(p.ID, p.Resources[0].ID, false); e == nil {
		t.Fatal("claimed edited service")
	}
	_, e = fresh().Remove(p.ID, "", "")
	check(t, e)
	cat, e = fresh().List()
	check(t, e)
	if len(cat.Plugins) != 2 || len(cat.Existing) != 2 {
		t.Fatal("reclaimed external edit")
	}
	rows, e = legacy.List(t.Context())
	check(t, e)
	if len(rows) != 3 || rows[2].URL != "https://changed.test" || readFile(t, path) != old {
		t.Fatal("external edit overwritten")
	}
}

func TestConfirmOldScope(t *testing.T) {
	for _, share := range []bool{false, true} {
		s := New(t.TempDir(), endpoint, nil)
		cat, e := s.Save("", "test", skill("meeting"))
		check(t, e)
		id := cat.Focus
		cat, e = s.Save(id, "", server("docs"))
		check(t, e)
		sk, mc := cat.Plugins[0].Resources[0], cat.Plugins[0].Resources[1]
		st, e := s.load()
		check(t, e)
		check(t, s.deliver(st, id, sk, "codex", false))
		entry := s.entry(mc, "claude", "legacy")
		check(t, entry.Commit("", true, func(digest string) error {
			st.Written[key(mc.ID, "claude")] = receipt{ID: mc.ID, Key: "claude/docs", Digest: digest, Binding: "legacy", Server: st.Data[mc.ID].Server}
			return nil
		}))
		raw := legacyCatalogJSON(t, s, st, 1)
		old := strings.ReplaceAll(strings.ReplaceAll(raw, `"enabled":true,"resources"`, `"enabled":{"claude":true,"codex":false},"resources"`), `"selected":true`, `"selected":{"claude":true,"codex":false}`)
		put(t, s.path(), old)
		for range 2 {
			s = New(s.home, endpoint, nil)
			check(t, s.Start())
			cat, e = s.List()
			check(t, e)
			p := cat.Plugins[0]
			if p.Pending == nil || p.item(sk.ID).Pending == nil || p.item(mc.ID).Pending == nil || readFile(t, s.path()) != old {
				t.Fatal("premature resolution")
			}
		}
		if _, e = s.Switch(id, "", true); e == nil {
			t.Fatal("normal switch bypassed confirmation")
		}
		cat, e = s.ConfirmScope(id, "", share)
		check(t, e)
		backups, e := filepath.Glob(filepath.Join(s.home, ".portico", "backups", "plugins-v1-*.json"))
		check(t, e)
		if len(backups) != 1 || readFile(t, backups[0]) != old || !strings.Contains(readFile(t, s.path()), `"Schema":5`) {
			t.Fatal("missing original scope backup or migrated index")
		}
		if cat.Plugins[0].Resources[0].Written.Codex || cat.Plugins[0].Resources[0].Pending == nil || cat.Plugins[0].Resources[1].Pending == nil {
			t.Fatal("implicit expansion")
		}
		if !share {
			_, e = s.Switch(id, "", true)
			check(t, e)
		}
		for _, rid := range []string{sk.ID, mc.ID} {
			cat, e = s.ConfirmScope(id, rid, share)
			check(t, e)
		}
		for range 2 {
			check(t, New(s.home, endpoint, nil).Start())
		}
		for _, r := range cat.Plugins[0].Resources {
			if r.Pending != nil || r.Selected != share {
				t.Fatal("lost resolved choice")
			}
		}
		if cur, e := entry.Digest(); e != nil || cur != "" {
			t.Fatal("old key left")
		}
		if cat.Plugins[0].Resources[0].Written != (d.Clients{Claude: share, Codex: share}) {
			t.Fatal("shared copies")
		}
	}
}

func TestWithdrawalAfterRestart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires non-root")
	}
	for _, whole := range []bool{true, false} {
		for _, undo := range []bool{true, false} {
			s := New(t.TempDir(), endpoint, nil)
			cat, e := s.Save("", "", skill("bug"))
			check(t, e)
			id, rid := cat.Focus, cat.Plugins[0].Resources[0].ID
			target := rid
			if whole {
				target = ""
			}
			root := filepath.Join(s.home, ".codex", "skills")
			check(t, os.Chmod(root, 0500))
			cat, e = s.Switch(id, target, false)
			check(t, e)
			check(t, os.Chmod(root, 0700))
			r := cat.Plugins[0].Resources[0]
			if r.Issues["codex"] != "permission" || !r.Written.Codex || r.Written.Claude || r.Selected != whole || cat.Plugins[0].Enabled == whole {
				t.Fatal("lost partial withdrawal")
			}
			s = New(s.home, endpoint, nil)
			if whole {
				v, err := s.Draft(id, rid)
				check(t, err)
				v.Source += " edited"
				_, err = s.Save(id, "", v)
				if err == nil || err.Error() != "unfinished" {
					t.Fatal("allowed edit while withdrawal was pending")
				}
				if !cat.Plugins[0].Resources[0].Written.Codex || readFile(t, filepath.Join(root, "bug", "SKILL.md")) != skill("bug").Source {
					t.Fatal("paused edit retried or replaced a failed withdrawal")
				}
			}
			if undo {
				_, e = s.Switch(id, target, true)
				check(t, e)
			}
			cat, e = s.Retry(id, rid, "codex")
			check(t, e)
			r = cat.Plugins[0].Resources[0]
			if r.Issues["codex"] != "" || r.Written.Codex != undo || r.Written.Claude != undo {
				t.Fatal("stale withdrawal")
			}
		}
	}
}

func TestInitialAndAppend(t *testing.T) {
	for _, items := range [][]Draft{{server("docs")}, {skill("notes")}, {server("docs"), skill("notes")}} {
		for mask := 0; mask < 1<<len(items); mask++ {
			s := New(t.TempDir(), endpoint, nil)
			v, e := s.Preview(t.Context(), Import{Source: d.Input{Kind: "manual"}, Items: items})
			check(t, e)
			choices := map[string]bool{}
			for i, r := range v.Plugin.Resources {
				choices[r.ID] = mask&(1<<i) != 0
			}
			cat, e := s.Apply(t.Context(), v.Token, "test", choices)
			check(t, e)
			p := cat.Plugins[0]
			if p.Enabled != (mask != 0) || len(p.Resources) != len(items) {
				t.Fatal("initial state")
			}
			for _, r := range p.Resources {
				if r.Selected != choices[r.Kind+"/"+r.Name] || r.Kind == "skill" && (r.Written.Codex != r.Selected || r.Written.Claude != r.Selected) {
					t.Fatal("shared selection")
				}
			}
			extra := skill("extra")
			extra.Selected = false
			cat, e = s.Save(p.ID, "", extra)
			check(t, e)
			if cat.Plugins[0].Enabled != p.Enabled || cat.Plugins[0].Resources[len(items)].Selected {
				t.Fatal("append changed intent")
			}
		}
	}
	for _, v := range []Draft{server("docs"), skill("notes")} {
		s := New(t.TempDir(), endpoint, nil)
		v.Selected = false
		cat, e := s.Save("", "", v)
		check(t, e)
		if cat.Plugins[0].Enabled || cat.Plugins[0].Resources[0].Written.Any() {
			t.Fatal("initially on")
		}
		_, e = s.Switch(cat.Focus, "", true)
		check(t, e)
		cat, e = s.Save(cat.Focus, "", skill("extra"))
		check(t, e)
		if !cat.Plugins[0].Enabled || cat.Plugins[0].Resources[1].Written != both {
			t.Fatal("explicit append")
		}
	}
}

func localGitSource(t *testing.T, remote string) (string, func(...string)) {
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://"+filepath.ToSlash(root)+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", remote)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.email=test@example.org", "-c", "user.name=test", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	}
	git("init", "-b", "main")
	return root, git
}

func TestMovingGitReferenceAndSwitches(t *testing.T) {
	root, git := localGitSource(t, "https://github.com/example/changes.git")
	update := func(version string) {
		put(t, filepath.Join(root, "skills", "notes", "SKILL.md"), skill("notes").Source+version)
		put(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"docs":{"url":"https://example.org/`+version+`"}}}`)
		git("add", ".")
		git("commit", "-m", version)
	}
	update("v1")
	s := New(t.TempDir(), endpoint, nil)
	ctx := t.Context()
	in := Import{Source: d.Input{Kind: "github", Location: "example/changes", Branch: "main"}}
	v, e := s.Preview(ctx, in)
	check(t, e)
	cat, e := s.Apply(ctx, v.Token, "Demo", map[string]bool{"skill/notes": true, "mcp/docs": true})
	check(t, e)
	p := cat.Plugins[0]
	update("v2")
	for _, change := range []string{"branch", p.Resources[0].ID, p.Resources[1].ID, ""} {
		v, e = s.Preview(ctx, in)
		check(t, e)
		if !v.Update || v.Plugin.ID != p.ID {
			t.Fatal("new identity")
		}
		if change == "branch" {
			update("v3")
		} else {
			_, e = s.Switch(p.ID, change, false)
			check(t, e)
		}
		before := readFile(t, s.path())
		if _, e = s.Apply(ctx, v.Token, "", nil); e == nil || e.Error() != "stale" || before != readFile(t, s.path()) {
			t.Fatal("accepted stale preview", change)
		}
		if change != "" && change != "branch" {
			_, e = s.Switch(p.ID, change, true)
			check(t, e)
		}
	}
	v, e = s.Preview(ctx, in)
	check(t, e)
	cat, e = s.Apply(ctx, v.Token, "", nil)
	check(t, e)
	if cat.Plugins[0].Enabled || cat.Plugins[0].Resources[1].Written.Any() {
		t.Fatal("update woke plugin")
	}
	cat, e = New(s.home, endpoint, nil).Switch(p.ID, "", true)
	check(t, e)
	for _, c := range clients {
		if !strings.HasSuffix(readFile(t, filepath.Join(s.home, "."+c, "skills", "notes", "SKILL.md")), "v3") {
			t.Fatal("stale version")
		}
	}
	if cat.Plugins[0].Resources[0].ID != p.Resources[0].ID {
		t.Fatal("identity changed")
	}
}

func TestDeleteKeepsPluginAndPersonalChoices(t *testing.T) {
	for _, on := range []bool{true, false} {
		s := New(t.TempDir(), endpoint, nil)
		cat, e := s.Save("", "TAPD", server("tapd"))
		check(t, e)
		id := cat.Focus
		v := skill("defect")
		v.Selected = on
		cat, e = s.Save(id, "", v)
		check(t, e)
		cat, e = s.Remove(id, cat.Plugins[0].Resources[0].ID, "")
		check(t, e)
		p := cat.Plugins[0]
		if !p.Enabled || len(p.Resources) != 1 || p.Resources[0].Selected != on || p.Resources[0].Written.Claude != on || p.Resources[0].Written.Codex != on {
			t.Fatal("remaining choice changed")
		}
		root := t.TempDir()
		put(t, filepath.Join(root, "skills", "notes", "SKILL.md"), skill("notes").Source)
		pre, e := s.Preview(t.Context(), Import{Source: d.Input{Kind: "local", Location: root}})
		check(t, e)
		cat, e = s.Apply(t.Context(), pre.Token, "Source", map[string]bool{"skill/notes": true})
		check(t, e)
		id = cat.Focus
		cat, e = s.Save(id, "", skill("personal"))
		check(t, e)
		pid := cat.Plugins[1].Resources[1].ID
		if !on {
			_, e = s.Switch(id, "", false)
			check(t, e)
		}
		if _, e = s.Remove(id, "", ""); e == nil {
			t.Fatal("uninstalled personal skill")
		}
		cat, e = s.List()
		check(t, e)
		p = cat.Plugins[1]
		if p.Enabled != on || p.ID != id || p.item(pid) == nil || !p.item(pid).Selected || p.item(pid).Written.Any() != on {
			t.Fatal("blocked uninstall changed selection")
		}
	}
}

func TestGatewayNameOnResume(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	cat, err := s.Save("", "first", server("docs"))
	check(t, err)
	first, rid := cat.Focus, cat.Plugins[0].Resources[0].ID
	_, err = s.Save(first, "", skill("summary"))
	check(t, err)
	if _, err = s.Save("", "second", server("docs")); err == nil {
		t.Fatal("duplicate active name")
	}
	_, err = s.Switch(first, "", false)
	check(t, err)
	cat, err = s.Save("", "second", server("docs"))
	check(t, err)
	second := cat.Focus
	_, err = s.Switch(first, "", true)
	check(t, err)
	s = New(s.home, endpoint, nil)
	cat, err = s.List()
	check(t, err)
	if cat.Plugins[0].Resources[0].Status["codex"] != "gatewayConflict" || cat.Plugins[0].Resources[1].Written != both || cat.Plugins[1].Resources[0].Status["claude"] != "disconnected" {
		t.Fatal("resume replaced the active service or skipped an unrelated skill")
	}
	_, err = s.Switch(second, "", false)
	check(t, err)
	cat, err = s.Switch(first, rid, true)
	check(t, err)
	for _, c := range clients {
		if cat.Plugins[0].Resources[0].Status[c] != "disconnected" {
			t.Fatal("retry did not free the shared name")
		}
	}
}

func TestDisableCancelsPendingSkillRetry(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	blocked := filepath.Join(s.home, ".codex")
	put(t, blocked, "unrelated")
	cat, err := s.Save("", "", skill("notes"))
	check(t, err)
	id, rid := cat.Focus, cat.Plugins[0].Resources[0].ID
	if cat.Plugins[0].Resources[0].Status["codex"] != "failed" {
		t.Fatal("failed write required")
	}
	_, err = s.Switch(id, rid, false)
	check(t, err)
	check(t, os.Rename(blocked, blocked+".saved"))
	cat, err = New(s.home, endpoint, nil).Retry(id, rid, "codex")
	check(t, err)
	r := cat.Plugins[0].Resources[0]
	for _, c := range clients {
		if _, err = os.Stat(filepath.Join(s.home, "."+c, "skills", "notes")); !os.IsNotExist(err) || r.Status[c] != "off" || r.Issues[c] != "" || r.Written.Has(c) {
			t.Fatal("retry recreated unselected skill")
		}
	}
}
