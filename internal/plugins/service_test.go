package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	m "portico/internal/mcpgateway/domain"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

const endpoint = "http://127.0.0.1:18100/mcp"

var both = d.Clients{Claude: true, Codex: true}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	check(t, err)
	return string(b)
}
func put(t *testing.T, path, body string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(path), 0700))
	check(t, os.WriteFile(path, []byte(body), 0600))
}
func skill(name string) Draft {
	return Draft{Title: name, Source: "---\nname: " + name + "\ndescription: demo\nmetadata:\n  requires: [hidden]\n---\nBody", Clients: both}
}
func server(name string) Draft {
	return Draft{Server: &m.McpServer{Name: name, Type: m.ServerTypeHTTP, URL: "https://example.org/mcp", Headers: map[string]string{"X-Account": "secret"}}, Clients: both}
}

func TestCreationAndRename(t *testing.T) {
	for _, first := range []bool{false, true} {
		home := t.TempDir()
		s := New(home, endpoint, nil)
		a, b := skill("change-summary"), server("archive")
		if first {
			a, b = b, a
		}
		cat, err := s.Save("", "", a)
		check(t, err)
		id := cat.Focus
		_, err = s.Save(id, "", b)
		check(t, err)
		_, err = s.Save(id, "", skill("release-notes"))
		check(t, err)
		before, err := s.load()
		check(t, err)
		_, err = s.Rename(id, "版本发布助手")
		check(t, err)
		s = New(home, endpoint, nil)
		after, err := s.load()
		check(t, err)
		if len(after.Plugins) != 1 || len(after.find(id).Resources) != 3 || after.find(id).Name != "版本发布助手" {
			t.Fatal("ownership")
		}
		after.find(id).Name = before.find(id).Name
		if hash(before) != hash(after) {
			t.Fatal("rename touched resources")
		}
		for _, name := range []string{"  ", "版本发布助手"} {
			if _, err = s.Save("", name, skill("duplicate")); err == nil {
				t.Fatal("invalid name")
			}
		}
		doc, err := Convert(Document{Raw: skill("test").Source}, true)
		check(t, err)
		doc.Body = "new"
		doc.Description = "multiline\nfield"
		doc, err = Convert(doc, false)
		check(t, err)
		if !strings.Contains(doc.Raw, "requires: [hidden]") {
			t.Fatal("metadata lost")
		}
	}
}

func TestMigrationAndSelection(t *testing.T) {
	home := t.TempDir()
	store := skills.Store{Home: home}
	b := d.Bundle{"SKILL.md": {Data: []byte(skill("report").Source)}}
	sk := d.Skill{Name: "report", Clients: both, Digest: b.Digest()}
	check(t, store.Save(d.State{Sources: []d.Source{{Kind: "manual", Location: "report", Skills: []d.Skill{sk}}}, Bundles: map[string]d.Bundle{b.Digest(): b}}))
	put(t, filepath.Join(home, ".portico", "plugins.json.tmp"), "{")
	s := New(home, endpoint, nil)
	cat, err := s.List()
	check(t, err)
	p := cat.Plugins[0]
	check(t, s.Start())
	_, err = s.Save(p.ID, "", server("tapd"))
	check(t, err)
	cat, err = s.List()
	check(t, err)
	p = cat.Plugins[0]
	rid := p.Resources[1].ID
	codex := filepath.Join(home, ".codex", "config.toml")
	saved := readFile(t, codex)
	if !strings.Contains(saved, "X-Portico-Binding") || strings.Contains(saved, "secret") {
		t.Fatal("binding")
	}
	_, err = s.Switch(p.ID, rid, "claude", false)
	check(t, err)
	_, err = s.Switch(p.ID, "", "claude", false)
	check(t, err)
	cat, err = s.Switch(p.ID, "", "claude", true)
	check(t, err)
	if cat.Plugins[0].Resources[1].Selected.Claude || strings.Contains(readFile(t, filepath.Join(home, ".claude.json")), "tapd") {
		t.Fatal("implicitly enabled")
	}
	cat, err = s.Switch(p.ID, p.Resources[0].ID, "claude", false)
	check(t, err)
	if cat.Plugins[0].Enabled.Claude || saved != readFile(t, codex) {
		t.Fatal("client isolation")
	}
	if _, err = s.Switch(p.ID, "", "claude", true); err == nil {
		t.Fatal("empty selection")
	}
	_, err = s.Remove(p.ID, rid, "")
	check(t, err)
	if strings.Contains(readFile(t, codex), "tapd") {
		t.Fatal("mcp left")
	}
	cat, err = s.Remove(p.ID, p.Resources[0].ID, "")
	check(t, err)
	if len(cat.Plugins) != 0 {
		t.Fatal("empty plugin")
	}
}

func TestImportConflictRetry(t *testing.T) {
	home := t.TempDir()
	s := New(home, endpoint, nil)
	check(t, s.Start())
	cfg := filepath.Join(home, ".codex", "config.toml")
	original := "# keep\n[mcp_servers.docs]\nenabled=false\nurl='https://example.org/mcp'\n"
	put(t, cfg, original)
	inputs := []Import{
		{Source: d.Input{Kind: "manual"}, Items: []Draft{server("docs"), server("own")}},
		{Source: d.Input{Kind: "config"}, Config: "mcpServers:\n  docs:\n    url: https://example.org/mcp\n  own:\n    url: https://example.org/mcp"},
		{Source: d.Input{Kind: "config"}, Config: `{"mcpServers":{"docs":{"url":"https://example.org/mcp"},"own":{"url":"https://example.org/mcp"}}}`},
	}
	var v Preview
	for _, in := range inputs {
		var err error
		v, err = s.Preview(t.Context(), in)
		check(t, err)
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), "secret") || v.Plugin.Resources[0].Status["codex"] != "conflict" || readFile(t, cfg) != original {
			t.Fatal("preview")
		}
	}
	cat, err := s.Apply(t.Context(), v.Token, "team", map[string]d.Clients{"mcp/docs": both, "mcp/own": both})
	check(t, err)
	installed := readFile(t, cfg)
	if !strings.Contains(installed, original) || !strings.Contains(installed, "own") || cat.Plugins[0].Resources[0].Status["codex"] != "conflict" {
		t.Fatal("conflict")
	}
	put(t, cfg, strings.Replace(installed, "18100", "19999", 1))
	edited := readFile(t, cfg)
	_, err = s.Remove(cat.Focus, "", "")
	check(t, err)
	if readFile(t, cfg) != edited {
		t.Fatal("overwrote user changes")
	}
}

func TestUpdateAndUninstall(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	s := New(home, endpoint, nil)
	ctx := context.Background()
	for _, name := range []string{"prep", "knowledge"} {
		put(t, filepath.Join(dir, "skills", name, "SKILL.md"), skill(name).Source)
	}
	src := filepath.Join(dir, "skills", "knowledge", "templates", "file")
	put(t, src, "1")
	in := Import{Source: d.Input{Kind: "local", Location: dir}}
	v, err := s.Preview(ctx, in)
	check(t, err)
	cat, err := s.Apply(ctx, v.Token, "notes", map[string]d.Clients{"skill/prep": both, "skill/knowledge": both})
	check(t, err)
	id := cat.Focus
	if _, err = s.Remove(id, cat.Plugins[0].Resources[0].ID, ""); err == nil {
		t.Fatal("unprotected")
	}
	cat, err = s.Save(id, "", skill("minutes"))
	check(t, err)
	personal := cat.Plugins[0].Resources[2].ID
	local := filepath.Join(home, ".claude", "skills", "prep", "SKILL.md")
	put(t, local, "my work")
	put(t, filepath.Join(dir, "skills", "prep", "SKILL.md"), skill("prep").Source+" updated")
	put(t, src, "2")
	v, err = s.Preview(ctx, in)
	check(t, err)
	if !v.Update {
		t.Fatal("same source")
	}
	put(t, src, "3")
	if _, err = s.Apply(ctx, v.Token, "", nil); err == nil {
		t.Fatal("stale")
	}
	v, err = s.Preview(ctx, Import{UpdateID: id})
	check(t, err)
	cat, err = s.Apply(ctx, v.Token, "", nil)
	check(t, err)
	if readFile(t, local) != "my work" || readFile(t, filepath.Join(home, ".codex", "skills", "knowledge", "templates", "file")) != "3" {
		t.Fatal("unsafe update")
	}
	cat, err = s.Remove(id, "", "")
	check(t, err)
	if len(cat.Plugins) != 1 || cat.Plugins[0].Name != "notes（本地）" || cat.Plugins[0].Resources[0].ID != personal || readFile(t, local) != "my work" {
		t.Fatal("uninstall")
	}
}

func TestPinnedPublications(t *testing.T) {
	root := os.Getenv("PORTICO_SAMPLES")
	if root == "" {
		t.Skip("set PORTICO_SAMPLES")
	}
	for name, count := range map[string]int{"figma": 19, "notion": 14, "lark": 25} {
		t.Run(name, func(t *testing.T) {
			in := Import{Source: d.Input{Kind: "local", Location: filepath.Join(root, name)}}
			pub, err := read(t.Context(), in)
			check(t, err)
			if len(pub.Items) != count {
				t.Fatalf("got %d", len(pub.Items))
			}
			switch name {
			case "figma":
				if pub.Items["mcp/figma"].Server.Headers["X-Figma-Plugin-Bundle"] == "" {
					t.Fatal("missing header")
				}
			case "notion":
				if pub.Items["mcp/notion"].Server == nil {
					t.Fatal("missing server")
				}
			case "lark":
				home := t.TempDir()
				s := New(home, endpoint, nil)
				v, err := s.Preview(t.Context(), in)
				check(t, err)
				_, err = s.Apply(t.Context(), v.Token, "lark", map[string]d.Clients{"skill/lark-doc": both})
				check(t, err)
				check(t, New(home, endpoint, nil).Start())
				for _, cfg := range []string{".claude.json", ".codex/config.toml"} {
					if _, err := os.Stat(filepath.Join(home, cfg)); !os.IsNotExist(err) {
						t.Fatal("unexpected MCP config")
					}
				}
				for _, c := range clients {
					dirs, err := os.ReadDir(filepath.Join(home, "."+c, "skills"))
					check(t, err)
					if len(dirs) != 1 || dirs[0].Name() != "lark-doc" {
						t.Fatal("unexpected skills")
					}
					digest, err := (skills.Store{Home: home}).SkillDigest(c + "/lark-doc")
					check(t, err)
					if digest != pub.Items["skill/lark-doc"].Baseline {
						t.Fatal("mismatched bundle")
					}
				}
			}
		})
	}
}

func TestPartialDeliveryAndRetry(t *testing.T) {
	home := t.TempDir()
	s := New(home, endpoint, nil)
	// 非目录模拟一端无法访问，测试即使以 root 运行也不依赖文件模式。
	blocked := filepath.Join(home, ".codex")
	put(t, blocked, "external")
	cat, err := s.Save("", "", skill("only"))
	check(t, err)
	r := cat.Plugins[0].Resources[0]
	if r.Status["claude"] != "pending" || r.Status["codex"] != "failed" {
		t.Fatal(r.Status)
	}
	check(t, os.Rename(blocked, blocked+".old"))
	s = New(home, endpoint, nil)
	for range 2 {
		cat, err = s.Retry(cat.Focus, r.ID, "codex")
		check(t, err)
	}
	if cat.Plugins[0].Resources[0].Status["codex"] != "pending" {
		t.Fatal("failed to retry")
	}
	path := filepath.Join(home, ".codex", "skills", "only", "SKILL.md")
	if readFile(t, path) != skill("only").Source {
		t.Fatal("data mismatch")
	}
	put(t, path, "local change")
	cat, err = s.Remove(cat.Focus, r.ID, "")
	check(t, err)
	if len(cat.Notices) == 0 || readFile(t, path) != "local change" {
		t.Fatal("local changes lost")
	}
}

func TestIndependentAndSourceProtection(t *testing.T) {
	home := t.TempDir()
	s := New(home, endpoint, nil)
	check(t, s.IndependentGateway("codex", true))
	path := filepath.Join(home, ".codex", "config.toml")
	put(t, path, readFile(t, path)+"\n[another]\nkeep = 1\n")
	check(t, s.IndependentGateway("codex", false))
	if !strings.Contains(readFile(t, path), "keep = 1") {
		t.Fatal("unrelated config lost")
	}
	path = filepath.Join(home, ".claude.json")
	external := `{"mcpServers":{"portico":{"url":"https://example.local"}}}`
	put(t, path, external)
	for _, on := range []bool{true, false} {
		if s.IndependentGateway("claude", on) == nil || readFile(t, path) != external {
			t.Fatal("unknown ownership")
		}
	}
}

func TestGenericPluginAndBounds(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".codex-plugin/plugin.json"), `{"name":"other","skills":["./published","published/."],"mcpServers":"./service.json"}`)
	put(t, filepath.Join(root, "published", "single", "SKILL.md"), skill("single").Source)
	put(t, filepath.Join(root, "tests", "fake", "SKILL.md"), skill("fake").Source)
	put(t, filepath.Join(root, "service.json"), `{"mcp_servers":{"first":{"url":"https://example.org","http_headers":{"X-Value":"private"}},"second":{"url":"https://example.org","http_headers":{"X-Value":"other"}}}}`)
	in := Import{Source: d.Input{Location: root, Kind: "local"}}
	pub, err := read(t.Context(), in)
	check(t, err)
	if len(pub.Items) != 3 || pub.Items["mcp/first"].Server.Headers["X-Value"] != "private" {
		t.Fatal("wrong publication")
	}
	s := New(t.TempDir(), endpoint, nil)
	_, err = s.Preview(t.Context(), in)
	check(t, err)
	if _, err = os.Stat(s.path()); !os.IsNotExist(err) {
		t.Fatal("preview wrote catalog")
	}
	put(t, filepath.Join(root, ".codex-plugin/plugin.json"), `{"name":"other","skills":"../outside"}`)
	if _, err = s.Preview(t.Context(), in); err == nil {
		t.Fatal("outside root")
	}
}

func TestMixedSelectionAndIgnoredLegacyFields(t *testing.T) {
	home := t.TempDir()
	s := New(home, endpoint, nil)
	cat, err := s.Save("", "weekly", server("tapd"))
	check(t, err)
	id := cat.Focus
	for _, v := range []Draft{server("bitbucket"), skill("report"), skill("pr-check")} {
		cat, err = s.Save(id, "", v)
		check(t, err)
	}
	p := cat.Plugins[0]
	for i, r := range p.Resources {
		client := "claude"
		if i >= 2 {
			client = "codex"
		}
		_, err = s.Switch(id, r.ID, client, false)
		check(t, err)
	}
	// 未知旧字段只作为回归输入。重启后开关不能隐式拉起服务。
	raw := readFile(t, s.path())
	put(t, s.path(), strings.Replace(raw, `"name":"report"`, `"name":"report","requires":["tapd","bitbucket"]`, 1))
	s = New(home, endpoint, nil)
	check(t, s.Start())
	for _, c := range clients {
		_, err = s.Switch(id, "", c, false)
		check(t, err)
		cat, err = s.Switch(id, "", c, true)
		check(t, err)
	}
	for i, r := range cat.Plugins[0].Resources {
		if r.Selected.Claude != (i >= 2) || r.Selected.Codex != (i < 2) {
			t.Fatal("selection leaked", r.Name)
		}
		if i >= 2 {
			if readFile(t, filepath.Join(home, ".claude", "skills", r.Name, "SKILL.md")) != skill(r.Name).Source {
				t.Fatal("missing skill")
			}
			if _, err := os.Stat(filepath.Join(home, ".codex", "skills", r.Name)); !os.IsNotExist(err) {
				t.Fatal("unexpected skill")
			}
		}
	}
	for _, service := range []string{"tapd", "bitbucket"} {
		if strings.Contains(readFile(t, filepath.Join(home, ".claude.json")), service) || !strings.Contains(readFile(t, filepath.Join(home, ".codex", "config.toml")), service) {
			t.Fatal("unexpected service", service)
		}
	}
}

func TestAddedAndRemovedResourcesOnRefresh(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	s := New(home, endpoint, nil)
	old := filepath.Join(root, "skills", "one")
	put(t, filepath.Join(old, "SKILL.md"), skill("one").Source)
	in := Import{Source: d.Input{Kind: "local", Location: root}}
	preview, err := s.Preview(t.Context(), in)
	check(t, err)
	cat, err := s.Apply(t.Context(), preview.Token, "one", map[string]d.Clients{"skill/one": both})
	check(t, err)
	before := cat.Plugins[0].Resources[0]
	check(t, os.Rename(old, filepath.Join(root, "moved")))
	put(t, filepath.Join(root, "skills", "two", "SKILL.md"), skill("two").Source)
	for range 2 {
		preview, err = s.Preview(t.Context(), in)
		check(t, err)
		cat, err = s.Apply(t.Context(), preview.Token, "", nil)
		check(t, err)
		p := cat.Plugins[0]
		if len(p.Resources) != 2 || p.Resources[0].ID != before.ID || p.Resources[1].Selected.Any() {
			t.Fatal("unsafe reimport")
		}
		for _, c := range clients {
			if readFile(t, filepath.Join(home, "."+c, "skills", "one", "SKILL.md")) != skill("one").Source {
				t.Fatal("removed upstream item was deleted")
			}
		}
	}
}

func TestDocumentedExample(t *testing.T) {
	config := readFile(t, "../../docs/examples/plugin.yaml")
	in := Import{Source: d.Input{Kind: "config"}, Config: config}
	pub, err := read(t.Context(), in)
	check(t, err)
	if len(pub.Items) != 2 || string(pub.Items["skill/change-summary"].Bundle["templates/summary.md"].Data) != "# Summary\n" {
		t.Fatal("invalid example")
	}
}
