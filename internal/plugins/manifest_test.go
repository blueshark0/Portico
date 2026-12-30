package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	d "portico/internal/skills/domain"
)

func TestChromeManifestChoice(t *testing.T) {
	const repo = "ChromeDevTools/chrome-devtools-mcp"
	root, git := localGitSource(t, "https://github.com/"+repo+".git")
	put(t, filepath.Join(root, ".claude-plugin/plugin.json"), `{"name":"chrome-devtools-mcp","mcpServers":{"chrome-devtools":{"command":"npx","args":["--prefix","${CLAUDE_PLUGIN_DATA}","chrome-devtools-mcp@1.17.0"]}}}`)
	put(t, filepath.Join(root, ".codex-plugin/plugin.json"), `{"name":"chrome-devtools-mcp","author":{"name":"Google Chrome"},"mcpServers":{"chrome-devtools":{"command":"npx","args":["chrome-devtools-mcp@1.17.0"]}}}`)
	put(t, filepath.Join(root, "skills/chrome-devtools/SKILL.md"), skill("chrome-devtools").Source)
	git("add", ".")
	git("commit", "-m", "initial")
	ctx := t.Context()
	s := New(t.TempDir(), endpoint, nil)
	in := Import{Source: d.Input{Kind: "github", Location: repo}}
	v, err := s.Preview(ctx, in)
	check(t, err)
	if v.Plugin.Kind != "official" || len(v.ServerChoices) != 1 || v.ServerChoices[0].Name != "chrome-devtools" || v.ServerChoices[0].Selected != "" {
		t.Fatal(v)
	}
	opts := v.ServerChoices[0].Options
	if len(opts) != 2 || opts[0].Client != "claude" || !opts[0].NeedsPluginData || opts[1].Client != "codex" || opts[1].NeedsPluginData {
		t.Fatal(opts)
	}
	if _, err := s.Apply(ctx, v.Token, "", nil); err == nil {
		t.Fatal("unresolved preview accepted")
	}
	for _, bad := range []map[string]string{nil, {"chrome-devtools": "unknown"}, {"wrong": "codex"}, {"chrome-devtools": "codex", "extra": "codex"}} {
		if _, err := s.ResolveServers(v.Token, bad); err == nil {
			t.Fatal("accepted invalid selection", bad)
		}
	}
	selected := map[string]string{"chrome-devtools": "codex"}
	resolved, err := s.ResolveServers(v.Token, selected)
	check(t, err)
	selected["chrome-devtools"] = "claude"
	if resolved.Token == v.Token || len(resolved.ServerChoices) != 0 || len(resolved.Plugin.Resources) != 2 {
		t.Fatal(resolved)
	}
	if _, err := s.ResolveServers(v.Token, selected); err == nil {
		t.Fatal("reused selection token")
	}
	if _, err = os.Stat(s.path()); !os.IsNotExist(err) {
		t.Fatal("selection wrote catalog")
	}
	cat, err := s.Apply(ctx, resolved.Token, "", map[string]bool{"mcp/chrome-devtools": true})
	check(t, err)
	id := cat.Plugins[0].Resources[0].ID
	st, err := s.load()
	check(t, err)
	if !slices.Equal(st.Data[id].Server.Args, []string{"chrome-devtools-mcp@1.17.0"}) {
		t.Fatal("wrong command")
	}
	s = New(s.home, endpoint, nil)
	v, err = s.Preview(ctx, Import{UpdateID: cat.Focus})
	check(t, err)
	if !v.Update || v.ServerChoices[0].Selected != "codex" {
		t.Fatal("lost selection", v)
	}
	v, err = s.ResolveServers(v.Token, selected)
	check(t, err)
	if v.Plugin.Resources[0].Change != "update" || v.Plugin.Resources[0].ID != id {
		t.Fatal(v)
	}
	_, err = s.Apply(ctx, v.Token, "", nil)
	check(t, err)
	st, err = s.load()
	check(t, err)
	if st.Data[id].Server.Args[0] != "--prefix" || !st.find(cat.Focus).item(id).Selected {
		t.Fatal("update did not preserve identity and enabled state")
	}
}

func TestManifestSourcesAndStaleChoices(t *testing.T) {
	root := t.TempDir()
	s := New(t.TempDir(), endpoint, nil)
	ctx := t.Context()
	in := Import{Source: d.Input{Kind: "local", Location: root}}
	put(t, filepath.Join(root, ".claude-plugin/plugin.json"), `{"name":"docs","mcpServers":"./.mcp.json"}`)
	put(t, filepath.Join(root, ".codex-plugin/plugin.json"), `{"name":"docs","mcpServers":"./codex.json"}`)
	put(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"same":{"command":"same"},"a":{"command":"first"},"b":{"command":"left"}}}`)
	path := filepath.Join(root, "codex.json")
	put(t, path, `{"mcp_servers":{"same":{"command":"same"},"a":{"url":"https://example.org/private?secret"},"b":{"command":"right","args":["secret"]},"extra":{"command":"extra"}}}`)
	v, err := s.Preview(ctx, in)
	check(t, err)
	raw, err := json.Marshal(v)
	check(t, err)
	if len(v.ServerChoices) != 2 || v.ServerChoices[0].Name != "a" || strings.Contains(string(raw), "secret") {
		t.Fatal(string(raw))
	}
	selected := map[string]string{"a": "codex", "b": "claude"}
	if _, err = s.ResolveServers(v.Token, map[string]string{"a": "codex"}); err == nil {
		t.Fatal("partial choice accepted")
	}
	v, err = s.ResolveServers(v.Token, selected)
	check(t, err)
	r := v.Plugin.Resources
	if len(r) != 4 || r[0].OAuthState != "auto" || r[1].Endpoint != "stdio · left" || r[2].Name != "extra" || r[3].Name != "same" {
		t.Fatal(r)
	}
	put(t, path, `{"a":{"command":"changed"}}`)
	if _, err = s.Apply(ctx, v.Token, "", nil); err == nil || err.Error() != "stale" {
		t.Fatal("source changed")
	}
	v, err = s.Preview(ctx, in)
	check(t, err)
	_, err = s.Save("", "Other", skill("other"))
	check(t, err)
	if _, err = s.ResolveServers(v.Token, map[string]string{"a": "codex"}); err == nil || err.Error() != "stale" {
		t.Fatal("catalog changed")
	}
	put(t, path, `{"a":{"command":"left"},"a":{"command":"right"}}`)
	if _, err = s.Preview(ctx, in); err == nil {
		t.Fatal("duplicate inside single manifest")
	}
	put(t, path, `{"a":{"command":"first"}}`)
	v, err = s.Preview(ctx, in)
	check(t, err)
	if len(v.ServerChoices) != 0 || len(v.Plugin.Resources) != 3 {
		t.Fatal("identical definitions were not merged")
	}
}
