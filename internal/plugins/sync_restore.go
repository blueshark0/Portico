package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
	skills "portico/internal/skills/infrastructure"
)

func (s *Service) RestoreSync(raw, expected json.RawMessage, commit func() error) (err error) {
	catalog, _, err := decodeSync(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	localDigests := map[skillLocation]string{}
	current, err := s.exportSync(st, localDigests)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, expected) {
		return errors.New("sync_stale")
	}
	plan, err := s.planSync(st, catalog)
	if err != nil {
		return err
	}
	if len(plan.conflicts) > 0 {
		return errSyncConflict
	}
	catalogJSON, err := json.Marshal(plan.next)
	if err != nil {
		return err
	}
	var verify library
	if decodeCatalog(catalogJSON, &verify) != nil || !s.validReceipts(&verify) {
		return errSyncCatalog
	}

	var files skills.SkillTransaction
	defer files.Finish(&err)
	for path, target := range plan.remove {
		if err = files.Unlink(path, target); err != nil {
			return err
		}
	}
	for loc, digest := range localDigests {
		if plan.bundles[loc] != nil {
			continue
		}
		if err = files.Replace(s.shared(), loc.plugin, loc.name, digest, nil, false); err != nil {
			return err
		}
	}
	for loc, b := range plan.bundles {
		old := localDigests[loc]
		if b.Digest() == old {
			continue
		}
		if err = files.Replace(s.shared(), loc.plugin, loc.name, old, b, false); err != nil {
			return err
		}
	}
	for _, link := range plan.add {
		path, e := s.shared().ClientPath(link.client, link.name, true)
		if e != nil {
			return e
		}
		if err = files.Link(path, link.target); err != nil {
			return err
		}
	}
	err = s.restoreSections(st, plan.next, func() error {
		return s.commitSyncCatalog(st, catalogJSON, commit)
	})
	if err == nil {
		s.discardPreview()
		s.bind(plan.next)
	}
	return err
}

func (s *Service) restoreSections(st, next *library, commit func() error) error {
	for _, client := range clients {
		prev, want := st.Sections[client], next.Sections[client]
		if prev == want {
			continue
		}
		old, updated := d.Instructions{Text: prev}, d.Instructions{Text: want}
		set(&old.Clients, client, prev != "")
		set(&updated.Clients, client, want != "")
		save := commit
		commit = func() error {
			return (skills.Store{Home: s.home}).CommitFiles(&d.State{Instructions: updated}, old, nil, save)
		}
	}
	return commit()
}

func (s *Service) commitSyncCatalog(st *library, data []byte, commit func() error) error {
	if err := os.MkdirAll(filepath.Dir(s.path()), 0700); err != nil {
		return err
	}
	orig, err := os.ReadFile(s.path())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	existed := err == nil
	if !bytes.Equal(orig, st.lastSaved) {
		return errors.New("sync_stale")
	}
	if err = storage.AtomicWriteFile(s.path(), data, 0600); err != nil {
		return err
	}
	s.cachedInfo, s.cachedCatalog = nil, nil
	if err = commit(); err != nil {
		if existed {
			return errors.Join(err, storage.AtomicWriteFile(s.path(), orig, 0600))
		}
		return errors.Join(err, os.Remove(s.path()))
	}
	if st.hasState {
		_ = os.Remove(s.statePath())
	}
	return nil
}
