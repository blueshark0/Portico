package plugins

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	d "portico/internal/skills/domain"
)

func TestMarketplaceImportAndUpdate(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".claude-plugin/marketplace.json"), `{"plugins":[{"name":"team","source":"./plugins/team"},{"name":"dev","source":"./plugins/dev"}]}`)
	put(t, filepath.Join(root, ".agents/plugins/marketplace.json"), `{"plugins":[{"name":"dev","source":{"source":"local","path":"plugins/dev/"}}]}`)
	for _, client := range []string{"claude", "codex"} {
		put(t, filepath.Join(root, "plugins/dev/."+client+"-plugin/plugin.json"), `{"name":"dev","version":"0.3.0","skills":"./skills/"}`)
	}
	path := filepath.Join(root, "plugins/dev/skills/branch/SKILL.md")
	put(t, path, skill("branch").Source)
	put(t, filepath.Join(root, "plugins/team/.claude-plugin/plugin.json"), `{"name":"team","mcpServers":{"team":{"command":"team"}}}`)
	ctx := t.Context()
	s := New(t.TempDir(), endpoint, nil)
	in := Import{Source: d.Input{Kind: "local", Location: root}}
	list, err := s.Preview(ctx, in)
	check(t, err)
	want := []d.MarketplaceEntry{{Name: "dev", Subdir: "plugins/dev"}, {Name: "team", Subdir: "plugins/team"}}
	if !slices.Equal(list.Marketplace, want) || list.Token != "" || len(list.Plugin.Resources) != 0 {
		t.Fatal(list)
	}
	if _, err = os.Stat(s.path()); !os.IsNotExist(err) {
		t.Fatal("listing a marketplace wrote the catalog")
	}
	var ids []string
	for i, entry := range list.Marketplace {
		in.Entry = &entry
		v, err := s.Preview(ctx, in)
		check(t, err)
		if v.Update || v.Plugin.Source.Subdir != entry.Subdir || v.Plugin.Name != entry.Name || len(v.Plugin.Resources) != 1 || v.Plugin.Resources[0].Kind != []string{"skill", "mcp"}[i] {
			t.Fatal(v)
		}
		cat, err := s.Apply(ctx, v.Token, "", nil)
		check(t, err)
		ids = append(ids, cat.Focus)
	}
	s = New(s.home, endpoint, nil)
	st, err := s.load()
	check(t, err)
	if len(st.Plugins) != 2 || ids[0] == ids[1] || st.find(ids[0]).Version != "0.3.0" || st.find(ids[1]).Source.Subdir != "plugins/team" {
		t.Fatal("lost independent plugin sources")
	}
	put(t, path, skill("branch").Source+" next")
	for _, req := range []Import{
		{Source: in.Source, Entry: &want[0]},
		{Source: d.Input{Kind: "local", Location: root, Subdir: "plugins/dev"}},
		{UpdateID: ids[0]},
	} {
		v, err := s.Preview(ctx, req)
		check(t, err)
		if !v.Update || v.Plugin.ID != ids[0] || len(v.Plugin.Resources) != 1 || v.Plugin.Resources[0].Change != "update" {
			t.Fatal(v)
		}
	}
}

func TestMarketplaceSelectionValidation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".claude-plugin/marketplace.json")
	put(t, path, `{"plugins":[{"name":"dev","source":"./dev"}]}`)
	put(t, filepath.Join(root, "dev/.claude-plugin/plugin.json"), `{"name":"dev"}`)
	put(t, filepath.Join(root, "dev/skills/task/SKILL.md"), skill("task").Source)
	s := New(t.TempDir(), endpoint, nil)
	ctx := t.Context()
	in := Import{Source: d.Input{Kind: "local", Location: root}}
	for _, sub := range []string{"../dev", "other", "dev/skills"} {
		in.Entry = &d.MarketplaceEntry{Name: "dev", Subdir: sub}
		if _, err := s.Preview(ctx, in); err == nil {
			t.Fatal("accepted unlisted directory", sub)
		}
	}
	in.Entry = &d.MarketplaceEntry{Name: "dev", Subdir: "dev"}
	v, err := s.Preview(ctx, in)
	check(t, err)
	put(t, path, `{"plugins":[]}`)
	if _, err := s.Apply(ctx, v.Token, "", nil); err == nil || err.Error() != "stale" {
		t.Fatal("imported removed marketplace entry")
	}
	in.Entry = nil
	for _, source := range []string{`"../outside"`, `{"source":"github","repo":"example/dev"}`} {
		put(t, path, `{"plugins":[{"name":"dev","source":`+source+`}]}`)
		if _, err := s.Preview(ctx, in); err == nil {
			t.Fatal("accepted external source", source)
		}
	}
	if _, err := os.Stat(s.path()); !os.IsNotExist(err) {
		t.Fatal("invalid selection wrote the catalog")
	}
}

func TestGitMarketplaceSubdirectory(t *testing.T) {
	root, git := localGitSource(t, "https://github.com/example/market.git")
	put(t, filepath.Join(root, "nested/.agents/plugins/marketplace.json"), `{"plugins":[{"name":"dev","source":{"source":"local","path":"./dev"}}]}`)
	put(t, filepath.Join(root, "nested/dev/.codex-plugin/plugin.json"), `{"name":"dev","mcpServers":{"docs":{"command":"docs"}}}`)
	git("add", ".")
	git("commit", "-m", "initial")
	in := Import{Source: d.Input{Kind: "github", Location: "example/market", Branch: "main", Subdir: "nested"}}
	ctx := t.Context()
	s := New(t.TempDir(), endpoint, nil)
	list, err := s.Preview(ctx, in)
	check(t, err)
	if len(list.Marketplace) != 1 || list.Marketplace[0].Subdir != "nested/dev" {
		t.Fatal(list)
	}
	in.Entry = &list.Marketplace[0]
	v, err := s.Preview(ctx, in)
	check(t, err)
	cat, err := s.Apply(ctx, v.Token, "", nil)
	check(t, err)
	got := cat.Plugins[0].Source
	if got.Kind != "github" || got.Location != "https://github.com/example/market.git" || got.Subdir != "nested/dev" || got.Branch != "main" {
		t.Fatal(got)
	}
}
