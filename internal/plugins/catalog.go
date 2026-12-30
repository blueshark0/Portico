package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

const catalogSchema = 4

func (s *Service) bundles() skills.BundleStore {
	return skills.BundleStore{Root: filepath.Dir(s.path())}
}

func (s *Service) shared() skills.SharedSkills { return skills.SharedSkills{Home: s.home} }

func (s *Service) bundle(id string, v payload) (d.Bundle, error) {
	if v.Bundle != nil {
		return v.Bundle, nil
	}
	return s.shared().Load(id)
}

func (s *Service) backupCatalog(st *library) error {
	dir := filepath.Join(filepath.Dir(s.path()), "backups")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return errors.New("invalid_backup_directory")
	}
	name := fmt.Sprintf("plugins-v%d-%x.json", st.Schema, sha256.Sum256(st.original))
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode().IsRegular() {
			if data, err := os.ReadFile(path); err == nil && bytes.Equal(data, st.original) {
				return nil
			}
		}
		return errors.New("invalid_catalog_backup")
	} else if !os.IsNotExist(err) {
		return err
	}
	return storage.AtomicWriteFile(path, st.original, 0600)
}

func (s *Service) persist(st *library) (err error) {
	if st.batch != nil {
		return s.saveSwitchState(st)
	}
	if err = os.MkdirAll(filepath.Dir(s.path()), 0700); err != nil {
		return err
	}
	if st.original != nil {
		if err = s.backupCatalog(st); err != nil {
			log.Printf("plugins: catalog backup failed: %v", err)
			return errors.New("catalog_backup_failed")
		}
	}
	next := *st
	var tx skills.SkillTransaction
	defer tx.Finish(&err)
	migrating := st.Schema < catalogSchema
	if migrating {
		next.Written = maps.Clone(st.Written)
		next.Failures = maps.Clone(st.Failures)
	}
	copied := false
	for _, p := range st.Plugins {
		for _, r := range p.Resources {
			if r.Kind != "skill" {
				continue
			}
			v := st.Data[r.ID]
			if migrating && st.Schema == 3 && v.Bundle == nil {
				v.Bundle, err = s.bundles().Load(v.BundleDigest)
				if err != nil {
					return err
				}
			}
			if v.Bundle != nil {
				expected := v.BundleDigest
				if migrating {
					expected = ""
				}
				if err = tx.Replace(s.shared(), r.ID, expected, v.Bundle); err != nil {
					return err
				}
				if !copied {
					next.Data = maps.Clone(st.Data)
					copied = true
				}
				v.BundleDigest, v.Bundle = v.Bundle.Digest(), nil
				next.Data[r.ID] = v
			}
			if !skills.ValidBundleDigest(v.BundleDigest) {
				return skills.ErrInvalidSnapshot
			}
			if migrating {
				if err = s.migrateCopies(&tx, &next, r); err != nil {
					return err
				}
			}
		}
	}
	for id, digest := range st.removed {
		if err = tx.Replace(s.shared(), id, digest, nil); err != nil {
			return err
		}
	}
	next.removed = nil
	next.Schema = catalogSchema
	next.original = nil
	if st.hasState {
		next.Generation = uuid.NewString()
		next.hasState = false
	}
	data, err := json.Marshal(&next)
	if err != nil {
		return err
	}
	if st.original != nil {
		current, e := os.ReadFile(s.path())
		if e != nil {
			return e
		}
		if !bytes.Equal(current, st.original) {
			return errors.New("stale")
		}
	}
	if !bytes.Equal(st.lastSaved, data) {
		if err = storage.AtomicWriteFile(s.path(), data, 0600); err != nil {
			return err
		}
		next.lastSaved = data
		s.cachedInfo, s.cachedCatalog = nil, nil
		if st.hasState {
			_ = os.Remove(s.statePath())
		}
	}
	*st = next
	return nil
}

func (s *Service) migrateCopies(tx *skills.SkillTransaction, st *library, r Resource) error {
	target, err := s.shared().Path(r.ID)
	if err != nil {
		return err
	}
	for _, c := range clients {
		k := key(r.ID, c)
		rec, ok := st.Written[k]
		if !ok {
			continue
		}
		path, e := s.shared().ClientPath(c, r.Name, false)
		if e != nil {
			return e
		}
		if cur, e := os.Readlink(path); e == nil && cur == target {
			rec.Digest = linkReceipt(r.ID)
			st.Written[k] = rec
			continue
		}
		digest, e := (skills.Store{Home: s.home}).SkillDigest(rec.Key)
		if e != nil {
			return e
		}
		if digest == "" || digest != rec.Digest || digest != st.Data[r.ID].BundleDigest {
			delete(st.Written, k)
			if digest != "" {
				st.Failures[k] = "conflict"
			}
			continue
		}
		if e = tx.RemoveCopy(path, digest); e != nil {
			return e
		}
		if e = tx.Link(path, target); e != nil {
			return e
		}
		rec.Digest = linkReceipt(r.ID)
		st.Written[k] = rec
	}
	return nil
}
