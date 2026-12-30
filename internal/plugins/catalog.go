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

	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

const catalogSchema = 3

func (s *Service) bundles() skills.BundleStore {
	return skills.BundleStore{Root: filepath.Dir(s.path())}
}

func (s *Service) bundle(v payload) (d.Bundle, error) {
	if v.Bundle != nil {
		return v.Bundle, nil
	}
	return s.bundles().Load(v.BundleDigest)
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

func (s *Service) persist(st *library) error {
	if err := os.MkdirAll(filepath.Dir(s.path()), 0700); err != nil {
		return err
	}
	if st.original != nil {
		if err := s.backupCatalog(st); err != nil {
			log.Printf("plugins: catalog backup failed: %v", err)
			return errors.New("catalog_backup_failed")
		}
	}
	store := s.bundles()
	next := *st
	changed := false
	for id, v := range st.Data {
		if v.Bundle == nil {
			continue
		}
		digest, err := store.Save(v.Bundle)
		if err != nil {
			return err
		}
		if !changed {
			next.Data = maps.Clone(st.Data)
			changed = true
		}
		v.BundleDigest, v.Bundle = digest, nil
		next.Data[id] = v
	}
	for _, p := range next.Plugins {
		for _, r := range p.Resources {
			if r.Kind == "skill" && !skills.ValidBundleDigest(next.Data[r.ID].BundleDigest) {
				return skills.ErrInvalidSnapshot
			}
		}
	}
	next.Schema = catalogSchema
	next.original = nil
	data, err := json.Marshal(&next)
	if err != nil {
		return err
	}
	if st.original != nil {
		current, err := os.ReadFile(s.path())
		if err != nil {
			return err
		}
		if !bytes.Equal(current, st.original) {
			return errors.New("stale")
		}
	}
	if err = storage.AtomicWriteFile(s.path(), data, 0600); err != nil {
		return err
	}
	*st = next
	if changed {
		s.pruneBundles(st)
	}
	return nil
}

func (s *Service) pruneBundles(st *library) {
	keep := map[string]bool{}
	for _, v := range st.Data {
		if v.BundleDigest != "" {
			keep[v.BundleDigest] = true
		}
	}
	if err := s.bundles().Prune(keep); err != nil {
		log.Printf("plugins: bundle cleanup failed: %v", err)
	}
}
