package infrastructure

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	d "portico/internal/skills/domain"
)

const maxBytes = 32 << 20
const maxFiles = 3000

// 来源只读取普通文件，不跟随清单、Skill 或附带文件中的符号链接。
func safePath(root, rel string) (string, error) {
	if rel == "" {
		rel = "."
	}
	if !filepath.IsLocal(rel) || strings.ContainsAny(rel, "\\:") {
		return "", fmt.Errorf("invalid relative path %q", rel)
	}
	dir := root
	for _, part := range strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/") {
		if strings.EqualFold(part, ".git") {
			return "", errors.New("invalid .git path")
		}
		dir = filepath.Join(dir, part)
		fi, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink blocked: %s", rel)
		}
	}
	return dir, nil
}

func manifest(root, name string, out any) (bool, error) {
	path, err := safePath(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return false, fmt.Errorf("invalid manifest: %s", name)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if err = json.Unmarshal(data, out); err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}

type budget struct{ files, bytes int }

func (b *budget) add(size int64) error {
	if size < 0 || size > maxBytes || b.bytes+int(size) > maxBytes || b.files >= maxFiles {
		return errors.New("skill source exceeds 32 MiB or 3000 files")
	}
	b.bytes += int(size)
	b.files++
	return nil
}

func readBundle(root string, limit *budget) (d.Bundle, error) {
	files := d.Bundle{}
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.EqualFold(e.Name(), ".git") {
			return errors.New("nested Git repository")
		}
		if e.IsDir() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported file: %s", path)
		}
		if err = limit.add(info.Size()); err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.ContainsAny(rel, "\\:") || strings.EqualFold(e.Name(), ".git") {
			return fmt.Errorf("invalid filename: %s", rel)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = d.File{Data: raw, Executable: info.Mode()&0111 != 0}
		return nil
	})
	return files, err
}

type header struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

func parse(raw []byte) (header, string, error) {
	var h header
	if len(raw) > 1<<20 || !utf8.Valid(raw) {
		return h, "", errors.New("invalid SKILL.md")
	}
	data := strings.ReplaceAll(string(bytes.TrimPrefix(raw, []byte{239, 187, 191})), "\r\n", "\n")
	meta, body, ok := strings.Cut(strings.TrimPrefix(data, "---\n")+"\n", "\n---\n")
	if !ok || !strings.HasPrefix(data, "---\n") || len(meta) > 16384 {
		return h, "", errors.New("missing or invalid SKILL.md frontmatter")
	}
	if err := yaml.Unmarshal([]byte(meta), &h); err != nil {
		return h, "", err
	}
	if !d.ValidName(h.Name) || strings.TrimSpace(h.Description) == "" {
		return h, "", errors.New("invalid skill name or empty description")
	}
	return h, strings.TrimSuffix(body, "\n"), nil
}

type plugin struct {
	Name, Version string
	Skills        json.RawMessage
}

func pluginDirs(root string) (map[string]string, []string, error) {
	dirs := map[string]string{}
	markets := []string{}
	for _, file := range []string{".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json"} {
		var doc struct {
			Plugins []struct {
				Name   string
				Source json.RawMessage
			}
		}
		found, err := manifest(root, file, &doc)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			continue
		}
		markets = append(markets, file)
		for _, item := range doc.Plugins {
			var path string
			if json.Unmarshal(item.Source, &path) != nil {
				var loc struct{ Source, Path string }
				if json.Unmarshal(item.Source, &loc) != nil || loc.Source != "local" {
					return nil, nil, fmt.Errorf("non-local marketplace entry: %s", item.Name)
				}
				path = loc.Path
			}
			if path == "" || !d.ValidName(item.Name) {
				return nil, nil, fmt.Errorf("invalid plugin entry: %s", item.Name)
			}
			p, err := safePath(root, path)
			if err != nil {
				return nil, nil, err
			}
			if old, exists := dirs[item.Name]; exists && old != p {
				return nil, nil, fmt.Errorf("conflicting plugin directories: %s", item.Name)
			}
			dirs[item.Name] = p
		}
	}
	if len(markets) == 0 {
		dirs[""] = root
	}
	return dirs, markets, nil
}

func skillRoots(dir string) ([]string, error) {
	if _, err := safePath(dir, "SKILL.md"); err == nil {
		return []string{dir}, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if _, err := safePath(p, "SKILL.md"); err == nil {
			roots = append(roots, p)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return roots, nil
}

func scan(root string, src d.Source) (d.Snapshot, error) {
	out := d.Snapshot{Source: src, Bundles: map[string]d.Bundle{}}
	root, err := safePath(root, src.Subdir)
	if err != nil {
		return out, err
	}
	dirs, markets, err := pluginDirs(root)
	if err != nil {
		return out, err
	}
	out.Source.Markets = markets
	seen := map[string]string{}
	var limit budget
	for expected, dir := range dirs {
		var meta plugin
		var supported d.Clients
		paths := map[string]bool{}
		for i, file := range []string{".claude-plugin/plugin.json", ".codex-plugin/plugin.json"} {
			var m plugin
			found, err := manifest(dir, file, &m)
			if err != nil {
				return out, err
			}
			if !found {
				continue
			}
			if !d.ValidName(m.Name) || (expected != "" && expected != m.Name) || (meta.Name != "" && (m.Name != meta.Name || m.Version != meta.Version)) {
				return out, fmt.Errorf("inconsistent plugin metadata: %s", dir)
			}
			meta = m
			if i == 0 {
				supported.Claude = true
			} else {
				supported.Codex = true
			}
			var custom []string
			if len(m.Skills) > 0 {
				var one string
				if json.Unmarshal(m.Skills, &one) == nil {
					custom = []string{one}
				} else if err := json.Unmarshal(m.Skills, &custom); err != nil {
					return out, err
				}
			}
			if len(custom) == 0 {
				custom = []string{"skills"}
			}
			for _, sub := range custom {
				paths[filepath.ToSlash(filepath.Clean(sub))] = true
			}
		}
		if meta.Name == "" {
			if expected != "" {
				return out, fmt.Errorf("missing plugin.json: %s", expected)
			}
			supported = d.Clients{Claude: true, Codex: true}
			paths["."] = true
			if _, err := safePath(dir, "skills"); err == nil {
				paths["skills"] = true
			} else if !os.IsNotExist(err) {
				return out, err
			}
		}
		for sub := range paths {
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
				files, err := readBundle(path, &limit)
				if err != nil {
					return out, err
				}
				h, _, err := parse(files["SKILL.md"].Data)
				if err != nil {
					return out, fmt.Errorf("%s: %w", path, err)
				}
				key := strings.ToLower(h.Name)
				if prev := seen[key]; prev != "" {
					if prev == path {
						continue
					}
					return out, fmt.Errorf("duplicate skill: %s", h.Name)
				}
				seen[key] = path
				skill := d.Skill{Name: h.Name, Title: h.Name, Description: h.Description, Plugin: meta.Name, Version: meta.Version, Supported: supported, Clients: supported, Digest: files.Digest()}
				for file := range files {
					skill.Files = append(skill.Files, file)
				}
				slices.Sort(skill.Files)
				out.Bundles[skill.Digest] = files
				out.Source.Skills = append(out.Source.Skills, skill)
			}
		}
	}
	slices.SortFunc(out.Source.Skills, func(a, b d.Skill) int { return strings.Compare(a.Name, b.Name) })
	if len(out.Source.Skills) == 0 {
		return out, errors.New("no SKILL.md found")
	}
	return out, nil
}
