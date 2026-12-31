package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func switchFixture(t *testing.T) (*Service, Plugin, Plugin) {
	t.Helper()
	s := New(t.TempDir(), endpoint, nil)
	for i, name := range []string{"first", "second"} {
		cat, err := s.Save("", name, skill("report"))
		check(t, err)
		id := cat.Focus
		_, err = s.Save(id, "", server("docs"))
		check(t, err)
		extra := skill("optional")
		extra.Selected = false
		_, err = s.Save(id, "", extra)
		check(t, err)
		if i == 0 {
			_, err = s.Switch(id, "", false)
			check(t, err)
		}
	}
	cat, err := s.List()
	check(t, err)
	return s, cat.Plugins[0], cat.Plugins[1]
}

func TestBatchSwitchHandoff(t *testing.T) {
	s, first, second := switchFixture(t)
	index := readFile(t, s.path())
	for _, pair := range [][2]Plugin{{first, second}, {second, first}} {
		enable, disable := pair[0], pair[1]
		changes := map[string]bool{enable.ID: true, disable.ID: false}
		cat, err := s.SwitchPlugins(changes)
		check(t, err)
		if len(cat.Notices) > 0 || readFile(t, s.path()) != index {
			t.Fatalf("handoff: %v", cat.Notices)
		}
		for _, c := range clients {
			path, err := s.shared().ClientPath(c, "report", false)
			check(t, err)
			link, err := os.Readlink(path)
			check(t, err)
			if link != filepath.Join(s.home, ".portico", "plugins", enable.ID, "skills", "report") {
				t.Fatal("wrong link owner")
			}
		}
		s = New(s.home, endpoint, nil)
		check(t, s.Start())
		cat, err = s.List()
		check(t, err)
		for _, p := range cat.Plugins {
			on := changes[p.ID]
			if p.Enabled != on || !p.Resources[0].Selected || !p.Resources[1].Selected || p.Resources[2].Selected || p.Resources[2].Written.Any() {
				t.Fatal("lost selection")
			}
			for _, c := range clients {
				if p.Resources[0].Written.Has(c) != on || on && p.Resources[1].Status[c] != "disconnected" || !on && p.Resources[1].Status[c] != "off" {
					t.Fatal("incorrect shared delivery")
				}
			}
		}
		before, err := os.Stat(s.statePath())
		check(t, err)
		if strings.Contains(readFile(t, s.statePath()), "secret") {
			t.Fatal("copied MCP credentials")
		}
		_, err = s.SwitchPlugins(changes)
		check(t, err)
		_, err = s.SwitchPlugins(map[string]bool{enable.ID: false, "missing": true})
		if err == nil {
			t.Fatal("invalid target")
		}
		after, err := os.Stat(s.statePath())
		check(t, err)
		if !os.SameFile(before, after) {
			t.Fatal("no-op or invalid batch wrote state")
		}
	}
}

func TestBatchSwitchConflictAndCheckpoint(t *testing.T) {
	s, first, second := switchFixture(t)
	_, err := s.SwitchPlugins(map[string]bool{second.ID: false})
	check(t, err)
	path, err := s.shared().ClientPath("claude", "report", true)
	check(t, err)
	put(t, filepath.Join(path, "SKILL.md"), "external")
	cat, err := s.SwitchPlugins(map[string]bool{first.ID: true, second.ID: true})
	check(t, err)
	if len(cat.Notices) == 0 || cat.Plugins[1].Resources[1].Status["claude"] != "gatewayConflict" || cat.Plugins[1].Resources[0].Status["codex"] != "conflict" || cat.Plugins[0].Resources[0].Written.Claude || !cat.Plugins[0].Resources[0].Written.Codex {
		t.Fatal("missed conflicts")
	}
	old := readFile(t, s.statePath())
	_, err = s.SwitchPlugins(map[string]bool{first.ID: false})
	check(t, err)
	_, err = s.Rename(first.ID, "renamed")
	check(t, err)
	put(t, s.statePath(), old)
	cat, err = New(s.home, endpoint, nil).List()
	check(t, err)
	if cat.Plugins[0].Enabled || cat.Plugins[0].Name != "renamed" || readFile(t, filepath.Join(path, "SKILL.md")) != "external" {
		t.Fatal("stale switch state or external file overwritten")
	}
}

func TestBatchSwitchRecovery(t *testing.T) {
	s, first, second := switchFixture(t)
	st, err := s.load()
	check(t, err)
	enable, disable := st.find(first.ID), st.find(second.ID)
	disable.Enabled, enable.Enabled = false, true
	st.batch = s.planSwitch(st, []*Plugin{disable, enable})
	check(t, s.saveSwitchState(st))
	for _, c := range clients {
		check(t, s.attempt(st, disable.ID, disable.Resources[0], c, false))
	}
	check(t, s.attempt(st, enable.ID, enable.Resources[0], "claude", true))
	s = New(s.home, endpoint, nil)
	check(t, s.Start())
	cat, err := s.List()
	check(t, err)
	r := cat.Plugins[0].Resources[0]
	if !r.Written.Claude || r.Written.Codex || r.Status["codex"] != "retry" || cat.Plugins[1].Resources[0].Written.Any() {
		t.Fatal("recovery lost partial handoff")
	}
	cat, err = s.Retry(first.ID, r.ID, "codex")
	check(t, err)
	if cat.Plugins[0].Resources[0].Written != both {
		t.Fatal("could not finish interrupted switch")
	}
}

func TestBatchNeverClaimsPreexistingLink(t *testing.T) {
	s, first, second := switchFixture(t)
	_, err := s.SwitchPlugins(map[string]bool{second.ID: false})
	check(t, err)
	r := first.Resources[0]
	path, err := s.shared().ClientPath("codex", r.Name, true)
	check(t, err)
	target, err := s.shared().Path(first.ID, r.Name)
	check(t, err)
	check(t, os.Symlink(target, path))
	st, err := s.load()
	check(t, err)
	p := st.find(first.ID)
	p.Enabled = true
	st.batch = s.planSwitch(st, []*Plugin{p})
	check(t, s.saveSwitchState(st))
	s = New(s.home, endpoint, nil)
	cat, err := s.List()
	check(t, err)
	if cat.Plugins[0].Resources[0].Written.Codex || cat.Plugins[0].Resources[0].Status["codex"] != "conflict" {
		t.Fatal("claimed external link")
	}
	_, err = s.SwitchPlugins(map[string]bool{first.ID: false})
	check(t, err)
	if got, err := os.Readlink(path); err != nil || got != target {
		t.Fatal("removed external link")
	}
}

func TestBatchSwitchRejectsDamagedState(t *testing.T) {
	s, first, second := switchFixture(t)
	_, err := s.SwitchPlugins(map[string]bool{first.ID: true, second.ID: false})
	check(t, err)
	state := readFile(t, s.statePath())
	index := readFile(t, s.path())
	past := time.Now().Add(-time.Hour)
	check(t, os.Chtimes(s.path(), past, past))
	_, err = s.List()
	check(t, err)
	if s.cachedInfo == nil {
		t.Fatal("index not cached")
	}
	external := strings.Replace(index, `"name":"first"`, `"name":"other"`, 1)
	next := s.path() + ".replacement"
	put(t, next, external)
	check(t, os.Chtimes(next, past, past))
	check(t, os.Rename(next, s.path()))
	if _, err = s.SwitchPlugins(map[string]bool{first.ID: false}); err == nil || readFile(t, s.statePath()) != state || readFile(t, s.path()) != external {
		t.Fatal("used cached index after replacement")
	}
	put(t, s.path(), index)
	put(t, s.statePath(), "{")
	if _, err = s.SwitchPlugins(map[string]bool{first.ID: false}); err == nil || readFile(t, s.statePath()) != "{" {
		t.Fatal("ignored damaged state")
	}
	for _, c := range clients {
		path, e := s.shared().ClientPath(c, "report", false)
		check(t, e)
		link, e := os.Readlink(path)
		check(t, e)
		if link != filepath.Join(s.home, ".portico", "plugins", first.ID, "skills", "report") {
			t.Fatal("changed link after validation failure")
		}
	}
}
