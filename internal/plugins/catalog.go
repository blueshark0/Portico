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
	"slices"
	"strings"

	"github.com/google/uuid"

	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

const catalogSchema = 5

type skillLocation struct{ plugin, name string }

func (st *library) removeSkill(plugin, name, digest string) {
	if st.removed == nil {
		st.removed = map[skillLocation]string{}
	}
	st.removed[skillLocation{plugin, name}] = digest
}

func (s *Service) checkSkillPaths(st *library) error {
	for _, p := range st.Plugins {
		if st.Schema == catalogSchema && !slices.ContainsFunc(p.Resources, func(r Resource) bool {
			return r.Kind == "skill" && st.Data[r.ID].Bundle != nil
		}) {
			continue
		}
		entries, err := s.shared().Entries(p.ID)
		if err != nil {
			return err
		}
		occupied := map[string]string{}
		for _, e := range entries {
			key := strings.ToLower(e.Name())
			if occupied[key] != "" {
				return fmt.Errorf("skill_path_conflict · %s", e.Name())
			}
			occupied[key] = e.Name()
		}
		seen := map[string]bool{}
		for _, r := range p.Resources {
			if r.Kind != "skill" {
				continue
			}
			key := strings.ToLower(r.Name)
			v := st.Data[r.ID]
			existing := occupied[key]
			adding := st.Schema == catalogSchema && v.Bundle != nil && v.BundleDigest == ""
			if seen[key] || existing != "" && (adding || existing != r.Name) {
				return fmt.Errorf("skill_path_conflict · %s", r.Name)
			}
			seen[key] = true
		}
	}
	return nil
}

func (s *Service) bundles() skills.BundleStore {
	return skills.BundleStore{Root: filepath.Dir(s.path())}
}

func (s *Service) shared() skills.SharedSkills { return skills.SharedSkills{Home: s.home} }

func (s *Service) bundle(plugin, name string, v payload) (d.Bundle, error) {
	if v.Bundle != nil {
		return v.Bundle, nil
	}
	return s.shared().Load(plugin, name)
}

func (s *Service) backupCatalog(st *library) error {
	if err := s.backup("plugins", st.Schema, st.original); err != nil {
		return err
	}
	if st.originalState != nil {
		return s.backup("plugin-state", st.Schema, st.originalState)
	}
	return nil
}

func (s *Service) backup(prefix string, schema int, data []byte) error {
	dir := filepath.Join(filepath.Dir(s.path()), "backups")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return errors.New("invalid_backup_directory")
	}
	name := fmt.Sprintf("%s-v%d-%x.json", prefix, schema, sha256.Sum256(data))
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode().IsRegular() {
			if prior, err := os.ReadFile(path); err == nil && bytes.Equal(prior, data) {
				return nil
			}
		}
		return errors.New("invalid_catalog_backup")
	} else if !os.IsNotExist(err) {
		return err
	}
	return storage.AtomicWriteFile(path, data, 0600)
}

func (s *Service) persist(st *library) (err error) {
	if st.batch != nil {
		return s.saveSwitchState(st)
	}
	if err = s.checkSkillPaths(st); err != nil {
		return err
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
			if migrating && v.Bundle == nil {
				switch st.Schema {
				case 4:
					v.Bundle, err = s.shared().Legacy(r.ID)
				case 3:
					v.Bundle, err = s.bundles().Load(v.BundleDigest)
				default:
					return skills.ErrInvalidSnapshot
				}
				if err != nil {
					return err
				}
			}
			if v.Bundle != nil {
				expected := v.BundleDigest
				if migrating {
					expected = ""
				}
				if err = tx.Replace(s.shared(), p.ID, r.Name, expected, v.Bundle, migrating); err != nil {
					return err
				}
				if !copied {
					next.Data = maps.Clone(st.Data)
					copied = true
				}
				if st.Schema != 4 {
					v.BundleDigest = v.Bundle.Digest()
				}
				v.Bundle = nil
				next.Data[r.ID] = v
			}
			if !skills.ValidBundleDigest(v.BundleDigest) {
				return skills.ErrInvalidSnapshot
			}
			if migrating {
				if err = s.migrateCopies(&tx, &next, p.ID, r); err != nil {
					return err
				}
			}
		}
	}
	for loc, digest := range st.removed {
		if err = tx.Replace(s.shared(), loc.plugin, loc.name, digest, nil, false); err != nil {
			return err
		}
	}
	next.removed = nil
	next.Schema = catalogSchema
	next.original = nil
	next.originalState = nil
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
		if st.Schema == 4 {
			state, e := os.ReadFile(s.statePath())
			if e != nil && !os.IsNotExist(e) {
				return e
			}
			if !bytes.Equal(state, st.originalState) {
				return errors.New("stale")
			}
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

func (s *Service) migrateCopies(tx *skills.SkillTransaction, st *library, plugin string, r Resource) error {
	target, err := s.shared().Path(plugin, r.Name)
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
		cur, linkErr := os.Readlink(path)
		if linkErr == nil && cur == target {
			rec.Digest = linkReceipt(r.ID)
			st.Written[k] = rec
			continue
		}
		if st.Schema == 4 {
			old := filepath.Join(s.home, ".portico", "plugins", "skills", r.ID)
			if linkErr != nil || cur != old {
				delete(st.Written, k)
				if !os.IsNotExist(linkErr) {
					st.Failures[k] = "conflict"
				}
				continue
			}
			if e = tx.Unlink(path, old); e != nil {
				return e
			}
			if e = tx.Link(path, target); e != nil {
				return e
			}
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
