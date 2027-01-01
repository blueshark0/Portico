package infrastructure

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
)

type Store struct{ Home string }

func (s Store) file() string { return filepath.Join(s.Home, ".portico", "skills", "library.json") }

func (s Store) Load() (d.State, error) {
	var state d.State
	// 迁移完成后旧入口只保留绑定兼容性，禁止第二个写入者重新分发旧数据。
	if _, e := os.Stat(filepath.Join(s.Home, ".portico", "plugins.json")); e == nil {
		return state, errors.New("use_plugin_manager")
	} else if !os.IsNotExist(e) {
		return state, e
	}
	raw, err := os.ReadFile(s.file())
	if err == nil {
		if err = json.Unmarshal(raw, &state); err != nil {
			return state, err
		}
	} else if !os.IsNotExist(err) {
		return state, err
	}
	if state.Previous == nil {
		state.Previous = map[string]d.Source{}
	}
	if state.Installed == nil {
		state.Installed = map[string]string{}
	}
	if state.Bundles == nil {
		state.Bundles = map[string]d.Bundle{}
	}
	return state, nil
}

func (s Store) Save(st d.State) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(s.file()), 0700); err != nil {
		return err
	}
	return storage.AtomicWriteFile(s.file(), raw, 0600)
}

const start = "<!-- portico:skills -->"
const end = "<!-- /portico:skills -->"

func instructions(before []byte, old, next string) ([]byte, error) {
	if strings.Contains(next, start) || strings.Contains(next, end) {
		return nil, errors.New("invalid Portico instruction markers")
	}
	raw := string(before)
	block := func(s string) string {
		if s == "" {
			return ""
		}
		return start + "\n" + s + "\n" + end + "\n"
	}
	if old != "" {
		if strings.Count(raw, start) != 1 || strings.Count(raw, end) != 1 || !strings.Contains(raw, block(old)) {
			return nil, errors.New("instructions_changed")
		}
		return []byte(strings.Replace(raw, block(old), block(next), 1)), nil
	}
	if strings.Contains(raw, start) || strings.Contains(raw, end) {
		return nil, errors.New("instructions_changed")
	}
	if len(raw) > 0 && !strings.HasSuffix(raw, "\n") {
		raw += "\n"
	}
	return []byte(raw + block(next)), nil
}

func writeBundle(dir string, b d.Bundle) error {
	for path, file := range b {
		if !fs.ValidPath(path) || !filepath.IsLocal(path) || strings.ContainsAny(path, "\\:") || path == "." {
			return fmt.Errorf("invalid asset: %s", path)
		}
		name := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if file.Executable {
			mode = 0700
		}
		if err := os.WriteFile(name, file.Data, mode); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) SkillDigest(key string) (string, error) {
	_, v, err := s.inspect(key)
	return v, err
}
func (s Store) inspect(key string) (string, string, error) {
	client, name, ok := strings.Cut(key, "/")
	if !ok || !d.ValidName(name) || (client != "claude" && client != "codex") || !filepath.IsLocal(name) {
		return "", "", errors.New("invalid skill destination")
	}
	dir := filepath.Join(s.Home, "."+client, "skills", name)
	for _, parent := range []string{filepath.Dir(filepath.Dir(dir)), filepath.Dir(dir)} {
		if info, e := os.Lstat(parent); e == nil && !info.IsDir() {
			return dir, "", errors.New("unsafe skill parent")
		} else if e != nil && !os.IsNotExist(e) {
			return dir, "", e
		}
	}
	fi, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return dir, "", nil
	}
	if err != nil {
		return dir, "", err
	}
	if !fi.IsDir() {
		return dir, "external", nil
	}
	b, err := readBundle(dir, &budget{})
	if err != nil {
		return dir, "external", nil
	}
	return dir, b.Digest(), nil
}

func (s Store) Status(st d.State, desired map[string]string) (map[string]string, map[string]string) {
	synced, issues := map[string]string{}, map[string]string{}
	for key, digest := range desired {
		_, current, err := s.inspect(key)
		switch {
		case err != nil:
			issues[key] = "unreadable"
		case current == "":
			issues[key] = "missing"
		case current != st.Installed[key]:
			issues[key] = "conflict"
		case digest != current:
			issues[key] = "outdated"
		default:
			synced[key] = digest
		}
	}
	for key := range st.Installed {
		if desired[key] == "" {
			issues[key] = "conflict"
		}
	}
	return synced, issues
}

func (s Store) Commit(st *d.State, old d.Instructions, desired map[string]string, advance func() error) (err error) {
	return s.CommitFiles(st, old, desired, func() error {
		if advance != nil {
			if err := advance(); err != nil {
				return err
			}
		}
		return s.Save(*st)
	})
}

// CommitFiles 只替换与安装记录相符的目录，保存回执前保留旧版以便回滚。
func (s Store) CommitFiles(st *d.State, old d.Instructions, desired map[string]string, save func() error) (err error) {
	var undo, cleanup []func()
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
		}
		for _, fn := range cleanup {
			fn()
		}
	}()
	keys := map[string]bool{}
	for k := range st.Installed {
		keys[k] = true
	}
	for k := range desired {
		keys[k] = true
	}
	for key := range keys {
		dir, current, e := s.inspect(key)
		if e != nil {
			return e
		}
		want, owned := desired[key], st.Installed[key]
		if current != "" && current != owned {
			// 用户手动替换的目录不再归 Portico 所有。
			delete(st.Installed, key)
			continue
		}
		if current == want {
			if want == "" {
				delete(st.Installed, key)
			}
			continue
		}
		parent := filepath.Dir(dir)
		if err = os.MkdirAll(parent, 0700); err != nil {
			return err
		}
		tmp, e := os.MkdirTemp(parent, ".portico-skill-")
		if e != nil {
			return e
		}
		cleanup = append(cleanup, func() { _ = os.RemoveAll(tmp) })
		fresh, backup := filepath.Join(tmp, "new"), filepath.Join(tmp, "old")
		if want != "" {
			files := st.Bundles[want]
			if files == nil || want != files.Digest() {
				return errors.New("invalid skill snapshot")
			}
			if err = writeBundle(fresh, files); err != nil {
				return err
			}
		}
		if current != "" {
			if err = os.Rename(dir, backup); err != nil {
				return err
			}
			undo = append(undo, func() {
				if e := os.Rename(backup, dir); e != nil {
					err = errors.Join(err, e)
					tmp = ""
				}
			})
			// 移走后再次验证，避免把检查期间用户刚修改的内容当作旧版本删除。
			moved, checkErr := readBundle(backup, &budget{})
			if checkErr != nil || moved.Digest() != owned {
				return errors.New("conflict")
			}
		}
		if want != "" {
			if err = os.Rename(fresh, dir); err != nil {
				return err
			}
			undo = append(undo, func() { err = errors.Join(err, os.Rename(dir, fresh)) })
			st.Installed[key] = want
		} else {
			delete(st.Installed, key)
		}
	}
	for _, client := range []string{"claude", "codex"} {
		prev, next := "", ""
		if old.Clients.Has(client) {
			prev = old.Text
		}
		if st.Instructions.Clients.Has(client) {
			next = st.Instructions.Text
		}
		if prev == next {
			continue
		}
		edit, e := s.instructionEdit(client, prev, next)
		if e != nil {
			return e
		}
		if bytes.Equal(edit.before, edit.after) {
			continue
		}
		if err = os.MkdirAll(filepath.Dir(edit.path), 0700); err != nil {
			return err
		}
		if err = storage.AtomicWriteFile(edit.path, edit.after, edit.mode); err != nil {
			return err
		}
		undo = append(undo, func() {
			if edit.existed {
				err = errors.Join(err, storage.AtomicWriteFile(edit.path, edit.before, edit.mode))
			} else {
				err = errors.Join(err, os.Remove(edit.path))
			}
		})
	}
	return save()
}

type instructionEdit struct {
	path          string
	mode          os.FileMode
	existed       bool
	before, after []byte
}

func (s Store) CheckInstructions(client, prev, next string) error {
	_, err := s.instructionEdit(client, prev, next)
	return err
}

func (s Store) instructionEdit(client, prev, next string) (instructionEdit, error) {
	base, ok := map[string]string{"claude": "CLAUDE.md", "codex": "AGENTS.md"}[client]
	if !ok {
		return instructionEdit{}, errors.New("invalid client")
	}
	name := filepath.Join(s.Home, "."+client, base)
	if fi, e := os.Lstat(filepath.Dir(name)); e == nil && !fi.IsDir() {
		return instructionEdit{}, errors.New("unsafe instructions directory")
	}
	mode := os.FileMode(0600)
	fi, e := os.Lstat(name)
	existed := e == nil
	if existed {
		if !fi.Mode().IsRegular() {
			return instructionEdit{}, errors.New("unsafe instructions file")
		}
		mode = fi.Mode().Perm()
	} else if !os.IsNotExist(e) {
		return instructionEdit{}, e
	}
	orig, e := os.ReadFile(name)
	if e != nil && !os.IsNotExist(e) {
		return instructionEdit{}, e
	}
	after, e := instructions(orig, prev, next)
	if e != nil {
		return instructionEdit{}, e
	}
	return instructionEdit{path: name, mode: mode, existed: existed, before: orig, after: after}, nil
}
