package infrastructure

import (
	"errors"
	"os"
	"path/filepath"

	d "portico/internal/skills/domain"
)

type SharedSkills struct{ Home string }

func (s SharedSkills) Path(id string) (string, error) {
	if !d.ValidName(id) || !filepath.IsLocal(id) {
		return "", ErrInvalidSnapshot
	}
	return filepath.Join(s.Home, ".portico", "plugins", "skills", id), nil
}

func (s SharedSkills) Check(id string) error {
	dir, err := s.Path(id)
	if err != nil {
		return err
	}
	if _, err = safePath(s.Home, filepath.Join(".portico", "plugins", "skills", id, "SKILL.md")); err != nil {
		return ErrInvalidSnapshot
	}
	if info, e := os.Lstat(filepath.Join(dir, "SKILL.md")); e != nil || !info.Mode().IsRegular() {
		return ErrInvalidSnapshot
	}
	return nil
}

func (s SharedSkills) Load(id string) (d.Bundle, error) {
	if err := s.Check(id); err != nil {
		return nil, err
	}
	dir, _ := s.Path(id)
	b, err := readBundle(dir, &budget{})
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return b, nil
}

func (s SharedSkills) ClientPath(client, name string, create bool) (string, error) {
	if (client != "claude" && client != "codex") || !d.ValidName(name) || !filepath.IsLocal(name) {
		return "", errors.New("invalid skill destination")
	}
	dir := s.Home
	for _, part := range []string{"." + client, "skills"} {
		dir = filepath.Join(dir, part)
		fi, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			if !create {
				continue
			}
			if err = os.Mkdir(dir, 0700); err != nil {
				return "", err
			}
			continue
		}
		if err != nil {
			return "", err
		}
		if !fi.IsDir() {
			return "", errors.New("unsafe skill parent")
		}
	}
	return filepath.Join(dir, name), nil
}

type SkillTransaction struct {
	undo    []func() error
	cleanup []func()
}

func (tx *SkillTransaction) Finish(err *error) {
	if *err != nil {
		for i := len(tx.undo) - 1; i >= 0; i-- {
			if e := tx.undo[i](); e != nil {
				*err = errors.Join(*err, e)
			}
		}
		return
	}
	for _, done := range tx.cleanup {
		done()
	}
}

func (tx *SkillTransaction) move(path string, verify func(string) error) error {
	tmp, e := os.MkdirTemp(filepath.Dir(path), ".portico-old-")
	if e != nil {
		return e
	}
	old := filepath.Join(tmp, "previous")
	if e = os.Rename(path, old); e != nil {
		_ = os.Remove(tmp)
		return e
	}
	tx.undo = append(tx.undo, func() error {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return errors.New("cannot restore " + old)
		}
		if err := os.Rename(old, path); err != nil {
			return err
		}
		return os.Remove(tmp)
	})
	if e = verify(old); e != nil {
		return e
	}
	tx.cleanup = append(tx.cleanup, func() {
		if verify(old) == nil {
			_ = os.RemoveAll(tmp)
		}
	})
	return nil
}

func (tx *SkillTransaction) RemoveCopy(path, digest string) error {
	return tx.move(path, func(old string) error {
		_, err := verifiedBundle(old, digest)
		return err
	})
}

func (tx *SkillTransaction) Replace(s SharedSkills, id, expected string, b d.Bundle) error {
	dir, err := s.Path(id)
	if err != nil {
		return err
	}
	parent := s.Home
	for _, part := range []string{".portico", "plugins", "skills"} {
		parent = filepath.Join(parent, part)
		if err = os.Mkdir(parent, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if fi, e := os.Lstat(parent); e != nil || !fi.IsDir() {
			return ErrInvalidSnapshot
		}
	}
	if b == nil {
		if expected == "" {
			return ErrInvalidSnapshot
		}
		return tx.RemoveCopy(dir, expected)
	}
	digest := b.Digest()
	if expected == "" {
		if _, e := os.Lstat(dir); e == nil {
			_, err = verifiedBundle(dir, digest)
			return err
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	tmp, err := os.MkdirTemp(parent, ".portico-new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err = writeBundle(tmp, b); err != nil {
		return err
	}
	if _, err = verifiedBundle(tmp, digest); err != nil {
		return err
	}
	if expected != "" {
		if err = tx.RemoveCopy(dir, expected); err != nil {
			return err
		}
	}
	if err = os.Rename(tmp, dir); err != nil {
		return err
	}
	tx.undo = append(tx.undo, func() error {
		if _, e := verifiedBundle(dir, digest); e != nil {
			return e
		}
		return os.RemoveAll(dir)
	})
	return nil
}

func (tx *SkillTransaction) Link(path, target string) error {
	if err := os.Symlink(target, path); err != nil {
		return err
	}
	tx.undo = append(tx.undo, func() error {
		if dst, e := os.Readlink(path); e != nil || dst != target {
			return errors.New("conflict")
		}
		return os.Remove(path)
	})
	return nil
}

func (tx *SkillTransaction) Unlink(path, target string) error {
	return tx.move(path, func(old string) error {
		if dst, e := os.Readlink(old); e != nil || dst != target {
			return errors.New("conflict")
		}
		return nil
	})
}
