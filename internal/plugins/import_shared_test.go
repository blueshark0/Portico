package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	d "portico/internal/skills/domain"
)

func TestImportRequiresCurrentPreview(t *testing.T) {
	s := New(t.TempDir(), endpoint, nil)
	ctx := t.Context()
	in := Import{Source: d.Input{Kind: "manual"}, Items: []Draft{skill("docs")}}
	choices := map[string]bool{"skill/docs": true}
	preview, err := s.Preview(ctx, in)
	check(t, err)
	path := filepath.Join(s.home, ".claude", "skills", "docs", "SKILL.md")
	put(t, path, skill("docs").Source+" personal")
	if _, err = s.Apply(ctx, preview.Token, "", choices); err == nil || err.Error() != "stale" {
		t.Fatal("new target was not reviewed")
	}
	preview, err = s.Preview(ctx, in)
	check(t, err)
	if _, err = s.Preview(ctx, Import{}); err == nil {
		t.Fatal("empty import")
	}
	if _, err = s.Apply(ctx, preview.Token, "", choices); err == nil || err.Error() != "stale" {
		t.Fatal("accepted earlier token after failed re-read")
	}
	if _, err = os.Stat(s.path()); !os.IsNotExist(err) {
		t.Fatal("obsolete preview wrote catalog")
	}
	preview, err = s.Preview(ctx, in)
	check(t, err)
	preview.Plugin.Resources[0].Change = "skip"
	in.Items[0].Source += " changed after preview"
	cat, err := s.Apply(ctx, preview.Token, "", choices)
	check(t, err)
	if !cat.Plugins[0].Enabled || !cat.Plugins[0].Resources[0].Selected || readFile(t, path) != skill("docs").Source+" personal" || readFile(t, filepath.Join(s.home, ".codex", "skills", "docs", "SKILL.md")) != skill("docs").Source {
		t.Fatal("caller modified private plan or overwrote external copy")
	}
}

func TestImportAmbiguousServerDefinitions(t *testing.T) {
	root := t.TempDir()
	s := New(t.TempDir(), endpoint, nil)
	for _, raw := range []string{
		`{"mcpServers":{"docs":{"url":"https://a"},"docs":{"url":"https://b"}}}`,
		`{"mcp_servers":{"docs":{"url":"https://a","url":"https://b"}}}`,
		`{"mcpServers":{"docs":{"url":"https://a"}},"mcp_servers":{"docs":{"url":"https://b"}}}`,
		`{"mcpServers":{"https://private.example/?key=secret":{"url":"bad"}}}`,
	} {
		put(t, filepath.Join(root, ".mcp.json"), raw)
		for _, in := range []Import{
			{Source: d.Input{Kind: "local", Location: root}},
			{Source: d.Input{Kind: "config"}, Config: raw},
		} {
			if _, err := s.Preview(t.Context(), in); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal("accepted ambiguous definition or exposed credentials")
			}
		}
	}
}

func TestUpdateKeepsPluginAndPersonalIdentity(t *testing.T) {
	ctx := t.Context()
	s := New(t.TempDir(), endpoint, nil)
	root := t.TempDir()
	path := filepath.Join(root, "team.yaml")
	put(t, path, "name: team\nmcpServers:\n  docs:\n    url: https://example.org")
	v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "config", Location: path}})
	check(t, err)
	cat, err := s.Apply(ctx, v.Token, "", map[string]bool{"mcp/docs": true})
	check(t, err)
	personal := skill("notes")
	personal.Title = "My notes"
	cat, err = s.Save(cat.Focus, "", personal)
	check(t, err)
	put(t, filepath.Join(root, "notes", "SKILL.md"), skill("notes").Source+" remote")
	put(t, path, readFile(t, path)+"\nskills: [notes]")
	v, err = s.Preview(ctx, Import{UpdateID: cat.Focus})
	check(t, err)
	r := v.Plugin.Resources[1]
	if !v.Update || !v.Plugin.Enabled || r.ID != cat.Plugins[0].Resources[1].ID || !r.Selected || r.Origin != "personal" || r.Change != "keep" || r.Title != personal.Title {
		t.Fatal("lost scope or replaced personal skill in preview")
	}
	other := filepath.Join(root, "other.yaml")
	check(t, os.Rename(path, other))
	if err = os.Symlink(other, path); err != nil {
		t.Skipf("symlink not available: %v", err)
	}
	if _, err = s.Preview(ctx, Import{UpdateID: cat.Focus}); err == nil {
		t.Fatal("changed canonical source under existing owner")
	}
}

func TestUpdateSkipsLibraryEditsOnBothClients(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	src := filepath.Join(root, "skills", "notes")
	put(t, filepath.Join(src, "SKILL.md"), skill("notes").Source)
	put(t, filepath.Join(src, "template"), "v1")
	s := New(t.TempDir(), endpoint, nil)
	v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	cat, err := s.Apply(ctx, v.Token, "", map[string]bool{"skill/notes": true})
	check(t, err)
	rid := cat.Plugins[0].Resources[0].ID
	st, err := s.load()
	check(t, err)
	st.Data[rid].Bundle["SKILL.md"] = d.File{Data: []byte(skill("notes").Source + " library edit")}
	st.Failures[key(rid, "codex")] = "ioError"
	check(t, s.persist(st))
	put(t, filepath.Join(src, "SKILL.md"), skill("notes").Source+" remote")
	put(t, filepath.Join(src, "template"), "v2")
	v, err = s.Preview(ctx, Import{UpdateID: cat.Focus})
	check(t, err)
	if !hasSkipped(v.Plugin.Resources[0].Diff) {
		t.Fatal("missing skipped file")
	}
	cat, err = s.Apply(ctx, v.Token, "", nil)
	check(t, err)
	for _, c := range clients {
		clientRoot := filepath.Join(s.home, "."+c, "skills", "notes")
		if readFile(t, filepath.Join(clientRoot, "SKILL.md")) != skill("notes").Source || readFile(t, filepath.Join(clientRoot, "template")) != "v2" {
			t.Fatal("propagated skipped library edit or missed safe change", c)
		}
		if r := cat.Plugins[0].Resources[0]; r.Issues[c] != "" || r.Status[c] != "pending" {
			t.Fatal("successful partial write incorrectly marked for retry", c, r.Status[c])
		}
	}
	_, err = s.Switch(cat.Focus, "", false)
	check(t, err)
	for _, c := range clients {
		if _, err = os.Stat(filepath.Join(s.home, "."+c, "skills", "notes")); !os.IsNotExist(err) {
			t.Fatal("clean updated copy was not withdrawn", c)
		}
	}
	s = New(s.home, endpoint, nil)
	cat, err = s.Switch(cat.Focus, "", true)
	check(t, err)
	for _, c := range clients {
		clientRoot := filepath.Join(s.home, "."+c, "skills", "notes")
		if r := cat.Plugins[0].Resources[0]; !r.Selected || r.Status[c] != "pending" || readFile(t, filepath.Join(clientRoot, "SKILL.md")) != skill("notes").Source+" library edit" || readFile(t, filepath.Join(clientRoot, "template")) != "v2" {
			t.Fatal("did not restore current library after explicit enable", c, r.Status[c])
		}
	}
}

func TestUpdateDoesNotAdoptMatchingExternalEdit(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	src := filepath.Join(root, "skills", "notes")
	put(t, filepath.Join(src, "SKILL.md"), skill("notes").Source)
	put(t, filepath.Join(src, "template"), "v1")
	s := New(t.TempDir(), endpoint, nil)
	v, err := s.Preview(ctx, Import{Source: d.Input{Kind: "local", Location: root}})
	check(t, err)
	cat, err := s.Apply(ctx, v.Token, "", map[string]bool{"skill/notes": true})
	check(t, err)
	dest := filepath.Join(s.home, ".claude", "skills", "notes")
	put(t, filepath.Join(dest, "template"), "v2")
	put(t, filepath.Join(src, "template"), "v2")
	put(t, filepath.Join(src, "SKILL.md"), skill("notes").Source+" v2")
	v, err = s.Preview(ctx, Import{UpdateID: cat.Focus})
	check(t, err)
	if !hasSkipped(v.Plugin.Resources[0].Diff) {
		t.Fatal("unmarked external change")
	}
	cat, err = s.Apply(ctx, v.Token, "", nil)
	check(t, err)
	if cat.Plugins[0].Resources[0].Status["claude"] != "conflict" || readFile(t, filepath.Join(dest, "SKILL.md")) != skill("notes").Source+" v2" {
		t.Fatal("incorrect partial receipt")
	}
	_, err = s.Remove(cat.Focus, "", "")
	check(t, err)
	if readFile(t, filepath.Join(dest, "template")) != "v2" {
		t.Fatal("removed external edit")
	}
}
