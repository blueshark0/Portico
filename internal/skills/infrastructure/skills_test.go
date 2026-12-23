package infrastructure

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	app "portico/internal/skills/application"
	d "portico/internal/skills/domain"
)

func put(t *testing.T, root, path, body string) {
	t.Helper()
	name := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	v, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(v)
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s: %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

const body = "---\nname: branch-naming\ndescription: Branch rules\n---\nUse short names."
const mainFile = "plugins/dev/skills/branch-naming/SKILL.md"

func fixture(t *testing.T, root string) {
	put(t, root, ".agents/plugins/marketplace.json", `{"plugins":[{"name":"dev","source":{"source":"local","path":"./plugins/dev"}}]}`)
	put(t, root, ".claude-plugin/marketplace.json", `{"plugins":[{"name":"dev","source":"./plugins/dev"}]}`)
	for _, base := range []string{".codex-plugin", ".claude-plugin"} {
		put(t, root, "plugins/dev/"+base+"/plugin.json", `{"name":"dev","version":"0.1.0","skills":"./skills/"}`)
	}
	put(t, root, mainFile, body)
	put(t, root, "plugins/dev/skills/branch-naming/references/info.md", "about")
}

func TestImportUpdateAndRestore(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	remote := t.TempDir()
	clone := filepath.Join(t.TempDir(), "clone")
	fixture(t, remote)
	gitCmd(t, remote, "init", "-b", "feature/test")
	gitCmd(t, remote, "add", ".")
	gitCmd(t, remote, "commit", "-m", "initial")
	gitCmd(t, remote, "clone", remote, clone)
	service := app.New(Store{home}, Repository{}, nil)
	preview, err := service.Preview(ctx, d.Input{Kind: "local", Location: clone}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	src := preview.Source
	if src.Kind != "clone" || src.Branch != "feature/test" || len(src.Markets) != 2 || len(src.Skills) != 1 || src.Skills[0].Plugin != "dev" || len(src.Skills[0].Files) != 2 {
		t.Fatalf("%+v", src)
	}
	targets := map[string]d.Clients{"branch-naming": {Claude: true, Codex: true}}
	put(t, home, ".claude/skills/branch-naming/SKILL.md", "personal")
	if err = service.Apply(ctx, preview.Token, targets); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(home, ".codex/skills/branch-naming/SKILL.md")
	if read(t, codex) != body || read(t, filepath.Join(home, ".claude/skills/branch-naming/SKILL.md")) != "personal" {
		t.Fatal("client collision")
	}
	view, _ := service.List()
	if view.Issues["claude/branch-naming"] != "conflict" {
		t.Fatal(view.Issues)
	}
	put(t, remote, mainFile, body+" New rule.")
	gitCmd(t, remote, "commit", "-am", "updated")
	next, err := service.Preview(ctx, d.Input{}, src.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !next.FastForward || !strings.Contains(next.Diff, "New rule") || gitCmd(t, clone, "rev-parse", "HEAD") != src.Revision {
		t.Fatalf("preview %+v", next)
	}
	put(t, clone, "untracked", "save")
	if err = service.Apply(ctx, next.Token, targets); err == nil || read(t, codex) != body {
		t.Fatalf("dirty %v", err)
	}
	if err = os.Remove(filepath.Join(clone, "untracked")); err != nil {
		t.Fatal(err)
	}
	if err = service.Apply(ctx, next.Token, targets); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, codex), "New rule") || gitCmd(t, clone, "rev-parse", "HEAD") != next.Source.Revision {
		t.Fatal("apply")
	}
	undo, err := service.Preview(ctx, d.Input{}, src.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Apply(ctx, undo.Token, targets); err != nil || read(t, codex) != body {
		t.Fatalf("restore: %v", err)
	}
	if gitCmd(t, clone, "rev-parse", "HEAD") != next.Source.Revision {
		t.Fatal("restore rewound user clone")
	}
	put(t, clone, "test", "private")
	gitCmd(t, clone, "add", ".")
	gitCmd(t, clone, "commit", "-m", "diverged")
	if _, err = service.Preview(ctx, d.Input{}, src.ID, false); err == nil {
		t.Fatal("allowed divergent history")
	}
}

func TestRejectUnsafeSources(t *testing.T) {
	for _, v := range []string{"https://bad.com/abc/def", "git@github.com:org/name?secret=1", "../oops/abc", "https://user:token@github.com/abc/def", "--upload-pack=x"} {
		if _, err := github(v); err == nil {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"user/repo", "git@github.com:user/repo.git", "https://github.com/user/repo"} {
		if _, err := github(v); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	fixture(t, dir)
	if _, err := scan(dir, d.Source{Subdir: "../private"}); err == nil {
		t.Fatal("escape")
	}
	put(t, dir, "plugins/dev/.codex-plugin/plugin.json", `{"name":"dev","version":"0.2.0"}`)
	if _, err := scan(dir, d.Source{}); err == nil {
		t.Fatal("mismatched versions")
	}
	fixture(t, dir)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, filepath.Dir(mainFile), "linked")); err == nil {
		if _, err := scan(dir, d.Source{}); err == nil {
			t.Fatal("linked files")
		}
	}
}

func TestDraftAndInstructions(t *testing.T) {
	home := t.TempDir()
	enabled := true
	svc := app.New(Store{home}, Repository{}, func(string) (bool, error) { return enabled, nil })
	path := filepath.Join(home, ".codex/skills/create-pr/SKILL.md")
	draft := d.Draft{Name: "create-pr", Description: "Write PR", Body: "Read template.md", Template: "## Tests", Clients: d.Clients{Codex: true}, Follow: true}
	if err := svc.SaveDraft(draft); err != nil {
		t.Fatal(err)
	}
	if _, v, err := parse([]byte(read(t, path))); err != nil || v != draft.Body {
		t.Fatalf("draft: %s %v", v, err)
	}
	enabled = false
	if err := svc.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("not removed")
	}
	enabled = true
	if err := svc.Sync(); err != nil {
		t.Fatal(err)
	}
	put(t, home, ".codex/skills/create-pr/SKILL.md", "user edits")
	state, _ := svc.List()
	if err := svc.Remove(state.Sources[0].ID); err != nil || read(t, path) != "user edits" {
		t.Fatal(err)
	}
	put(t, home, ".codex/AGENTS.md", "personal\n")
	file := filepath.Join(home, ".codex/AGENTS.md")
	if err := svc.SetInstructions(d.Instructions{Text: "rules", Clients: d.Clients{Codex: true}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, file), "rules") {
		t.Fatal("missing instructions")
	}
	if err := svc.SetInstructions(d.Instructions{}); err != nil || read(t, file) != "personal\n" {
		t.Fatal(err)
	}
}

func TestApplyRollback(t *testing.T) {
	home := t.TempDir()
	store := Store{home}
	st, _ := store.Load()
	files := d.Bundle{"SKILL.md": {Data: []byte(body)}}
	st.Bundles[files.Digest()] = files
	err := store.Commit(&st, d.Instructions{}, map[string]string{"claude/branch-naming": files.Digest()}, func() error { return errors.New("rejected") })
	if err == nil {
		t.Fatal("expected failure")
	}
	if _, err = os.Stat(filepath.Join(home, ".claude/skills/branch-naming")); !os.IsNotExist(err) {
		t.Fatal("orphan")
	}
}

func TestGitHubManagedImportAndChecks(t *testing.T) {
	// 用 Git 的 URL 映射替代外部网络，仍通过真实的 clone、archive 和分支解析。
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	gitCmd(t, home, "config", "--global", "url."+repo+".insteadOf", "https://github.com/demo/toolkit.git")
	gitCmd(t, repo, "init", "-b", "main")
	fixture(t, repo)
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "initial")
	store := Store{home}
	service := app.New(store, Repository{}, nil)
	ctx := t.Context()
	first, err := service.Preview(ctx, d.Input{Kind: "github", Location: "demo/toolkit", Daily: true}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if first.Source.Branch != "main" || first.Source.Location != "https://github.com/demo/toolkit.git" {
		t.Fatal(first.Source)
	}
	targets := map[string]d.Clients{"branch-naming": {Codex: true}}
	if err = service.Apply(ctx, first.Token, targets); err != nil {
		t.Fatal(err)
	}
	if err = service.Apply(ctx, first.Token, targets); err == nil {
		t.Fatal("replayed preview")
	}
	put(t, repo, mainFile, body+" rule 2")
	gitCmd(t, repo, "commit", "-am", "second")
	state, _ := store.Load()
	state.Sources[0].Checked = 0
	if err = store.Save(state); err != nil {
		t.Fatal(err)
	}
	service.CheckDue(ctx)
	view, err := service.List()
	if err != nil || !view.Sources[0].Available || view.Sources[0].Revision != first.Source.Revision {
		t.Fatalf("daily check %v %v", err, view)
	}
	copyPath := filepath.Join(home, ".codex/skills/branch-naming/SKILL.md")
	if read(t, copyPath) != body {
		t.Fatal("daily check installed unapproved content")
	}
	update, err := service.Preview(ctx, d.Input{}, first.Source.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	put(t, repo, mainFile, body+" rule 3")
	gitCmd(t, repo, "commit", "-am", "third")
	if err = service.Apply(ctx, update.Token, targets); err != nil {
		t.Fatal(err)
	}
	if read(t, copyPath) != body+" rule 2" {
		t.Fatal("did not install reviewed revision")
	}
}
