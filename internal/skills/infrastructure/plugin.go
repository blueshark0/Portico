package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	d "portico/internal/skills/domain"
)

// Publication 汇集清单和默认路径中的资源，不拉取远程 marketplace 条目。
type Publication struct {
	Input                              d.Input
	Marketplace                        []d.MarketplaceEntry
	Name, Version, Revision, Publisher string
	Bundles                            map[string]d.Bundle
	Servers                            map[string][]json.RawMessage
}

func marketplaceEntries(root, dir string) ([]d.MarketplaceEntry, error) {
	dirs, _, err := pluginDirs(dir)
	if err != nil {
		return nil, err
	}
	var entries []d.MarketplaceEntry
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(dirs)) {
		path := dirs[name]
		if path == dir || seen[path] {
			continue
		}
		subdir, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(subdir) {
			return nil, errors.New("invalid_root")
		}
		seen[path] = true
		entries = append(entries, d.MarketplaceEntry{Name: name, Subdir: filepath.ToSlash(subdir)})
	}
	return entries, nil
}

func ReadPlugin(ctx context.Context, in d.Input, entry *d.MarketplaceEntry) (Publication, error) {
	var out Publication
	in.Location = strings.TrimSpace(in.Location)
	if in.Subdir != "" {
		if !filepath.IsLocal(in.Subdir) {
			return out, errors.New("invalid_root")
		}
		in.Subdir = filepath.ToSlash(filepath.Clean(in.Subdir))
		if in.Subdir == "." {
			in.Subdir = ""
		}
	}
	in.Daily = false
	root := in.Location
	var err error
	switch in.Kind {
	case "local", "clone":
		if !filepath.IsAbs(root) {
			return out, errors.New("invalid_root")
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return out, err
		}
		in.Location = root
		in.Kind = "local"
	case "github":
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		in.Location, err = github(root)
		if err != nil {
			return out, err
		}
		temp, err := os.MkdirTemp("", "portico-publication-*")
		if err != nil {
			return out, err
		}
		defer os.RemoveAll(temp)
		repo := filepath.Join(temp, "repo")
		root = filepath.Join(temp, "tree")
		args := []string{"clone", "--bare", "--single-branch", "--depth=1"}
		if in.Branch != "" {
			if strings.HasPrefix(in.Branch, "-") {
				return out, errors.New("invalid_ref")
			}
			if _, err = git(ctx, temp, "check-ref-format", "refs/heads/"+in.Branch); err != nil {
				return out, err
			}
			args = append(args, "--branch", in.Branch)
		}
		if _, err = git(ctx, temp, append(args, "--", in.Location, repo)...); err != nil {
			return out, err
		}
		out.Revision, err = git(ctx, repo, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return out, err
		}
		if err = exportTree(ctx, repo, out.Revision, root); err != nil {
			return out, err
		}
	default:
		return out, errors.New("invalid_source")
	}
	out.Input = in
	dir, err := safePath(root, in.Subdir)
	if err != nil {
		return out, err
	}
	if entry != nil {
		entries, err := marketplaceEntries(root, dir)
		if err != nil || !slices.Contains(entries, *entry) {
			return out, errors.New("invalid_marketplace_entry")
		}
		in.Subdir = entry.Subdir
		out.Input = in
		dir, err = safePath(root, in.Subdir)
		if err != nil {
			return out, err
		}
	}
	paths := map[string]bool{}
	out.Servers = map[string][]json.RawMessage{}
	mcpPaths := map[string][]string{".mcp.json": nil}
	for _, client := range []string{"claude", "codex"} {
		file := "." + client + "-plugin/plugin.json"
		var meta struct {
			Name, Version      string
			Skills, McpServers json.RawMessage
			Author             json.RawMessage
		}
		found, err := manifest(dir, file, &meta)
		if err != nil {
			return out, err
		}
		if !found {
			continue
		}
		if meta.Name == "" || out.Name != "" && !strings.EqualFold(meta.Name, out.Name) {
			return out, errors.New("invalid_manifest")
		}
		out.Name = meta.Name
		var author struct{ Name string }
		if json.Unmarshal(meta.Author, &author) == nil && author.Name != "" {
			out.Publisher = author.Name
		}
		if meta.Version != "" {
			out.Version = meta.Version
		}
		var list []string
		if len(meta.Skills) == 0 {
			list = []string{"skills"}
		} else if err = pathsOf(meta.Skills, &list); err != nil {
			return out, err
		}
		for _, p := range list {
			paths[filepath.Clean(p)] = true
		}
		if len(meta.McpServers) > 0 {
			if meta.McpServers[0] == '{' {
				out.Servers[client] = append(out.Servers[client], meta.McpServers)
			} else {
				if err = pathsOf(meta.McpServers, &list); err != nil {
					return out, err
				}
				for _, p := range list {
					path := filepath.Clean(p)
					if !slices.Contains(mcpPaths[path], client) {
						mcpPaths[path] = append(mcpPaths[path], client)
					}
				}
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(mcpPaths)) {
		var raw json.RawMessage
		found, err := manifest(dir, path, &raw)
		if err != nil {
			return out, err
		}
		if found {
			owners := mcpPaths[path]
			if len(owners) == 0 {
				owners = []string{""}
			}
			for _, client := range owners {
				out.Servers[client] = append(out.Servers[client], raw)
			}
		} else if path != ".mcp.json" {
			return out, errors.New("missing_manifest")
		}
	}
	if entry != nil && out.Name != "" && out.Name != entry.Name {
		return out, errors.New("invalid_manifest")
	}
	hasManifest := out.Name != ""
	if !hasManifest {
		var pkg struct{ Name, Version string }
		if ok, e := manifest(dir, "package.json", &pkg); ok && e == nil {
			out.Publisher = pkg.Name
			out.Version = pkg.Version
		}
		out.Name = filepath.Base(strings.TrimSuffix(in.Location, ".git"))
		if in.Subdir != "" {
			out.Name = filepath.Base(dir)
		}
		if _, err := safePath(dir, "skills"); err == nil {
			paths["skills"] = true
		} else if os.IsNotExist(err) {
			paths["."] = true
		} else {
			return out, err
		}
	}
	out.Bundles = map[string]d.Bundle{}
	seen := map[string]bool{}
	var limit budget
	for sub := range paths {
		if fixtureDir(sub) {
			continue
		}
		base, err := safePath(dir, sub)
		if os.IsNotExist(err) && sub == "skills" {
			continue
		}
		if err != nil {
			return out, err
		}
		roots, err := skillRoots(base)
		if err != nil {
			return out, err
		}
		for _, path := range roots {
			if seen[path] {
				continue
			}
			seen[path] = true
			if fixtureDir(filepath.Base(path)) {
				continue
			}
			b, err := readBundle(path, &limit)
			if err != nil {
				return out, err
			}
			h, _, err := parse(b["SKILL.md"].Data)
			if err != nil {
				return out, err
			}
			if _, exists := out.Bundles[h.Name]; exists {
				return out, errors.New("duplicate_resource")
			}
			out.Bundles[h.Name] = b
		}
	}
	if entry == nil && !hasManifest && len(out.Bundles) == 0 && len(out.Servers) == 0 {
		out.Marketplace, err = marketplaceEntries(root, dir)
	}
	return out, err
}
func pathsOf(raw json.RawMessage, out *[]string) error {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		*out = []string{single}
		return nil
	}
	return json.Unmarshal(raw, out)
}

// ReadDeclaredSkill 将声明的目录视为单个技能，子目录只作为附件读取。
func ReadDeclaredSkill(root, rel string) (string, d.Bundle, error) {
	dir, err := safePath(root, rel)
	if err != nil || rel == "" {
		return "", nil, errors.New("invalid_root")
	}
	b, err := readBundle(dir, &budget{})
	if err != nil {
		return "", nil, err
	}
	h, _, err := parse(b["SKILL.md"].Data)
	return h.Name, b, err
}

func fixtureDir(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(filepath.Clean(path)), "/") {
		switch strings.ToLower(part) {
		case "test", "tests", "fixtures", "__tests__", "__fixtures__", "testdata":
			return true
		}
	}
	return false
}
