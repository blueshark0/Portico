package plugins

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"portico/internal/shared/storage"
	d "portico/internal/skills/domain"
)

type switchBatch struct {
	Links map[string]d.Clients
}

type legacyState struct {
	Enabled bool
	Syncing bool
}

type switchState struct {
	Generation string
	Checksum   string
	Enabled    map[string]bool
	Written    map[string]d.Clients
	Failures   map[string]string
	Legacy     map[string]legacyState
	Pending    *switchBatch `json:",omitempty"`
}

func (s *Service) catalogBytes() ([]byte, error) {
	info, err := os.Stat(s.path())
	if err != nil {
		return nil, err
	}
	if old := s.cachedInfo; old != nil && os.SameFile(old, info) && info.Size() == old.Size() && info.ModTime() == old.ModTime() {
		return s.cachedCatalog, nil
	}
	data, err := os.ReadFile(s.path())
	s.cachedInfo, s.cachedCatalog = nil, nil
	if err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > time.Second {
		s.cachedInfo, s.cachedCatalog = info, data
	}
	return data, err
}

func (s *Service) statePath() string {
	return filepath.Join(filepath.Dir(s.path()), "plugin-state.json")
}

func (st *library) catalogChecksum() string {
	return fmt.Sprintf("%x", sha256.Sum256(st.lastSaved))
}

func (s *Service) saveSwitchState(st *library) error {
	state := switchState{
		Generation: st.Generation,
		Checksum:   st.catalogChecksum(),
		Enabled:    map[string]bool{},
		Written:    map[string]d.Clients{},
		Failures:   st.Failures,
		Legacy:     map[string]legacyState{},
		Pending:    st.batch,
	}
	for _, p := range st.Plugins {
		state.Enabled[p.ID] = p.Enabled
		for _, r := range p.Resources {
			var written d.Clients
			for _, c := range clients {
				set(&written, c, st.Written[key(r.ID, c)].ID != "")
			}
			if written.Any() {
				state.Written[r.ID] = written
			}
			if r.LegacyID != 0 {
				v := st.Data[r.ID]
				state.Legacy[r.ID] = legacyState{v.LegacyEnabled, v.LegacySyncing}
			}
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return storage.AtomicWriteFile(s.statePath(), data, 0600)
}

func (s *Service) readSwitchState(st *library) error {
	data, err := os.ReadFile(s.statePath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Schema == 4 {
		st.originalState = data
	}
	var state switchState
	invalid := errors.New("invalid_plugin_state")
	if json.Unmarshal(data, &state) != nil || state.Checksum == "" {
		return invalid
	}
	if state.Generation != st.Generation {
		return nil
	}
	if state.Checksum != st.catalogChecksum() || len(state.Enabled) != len(st.Plugins) || state.Written == nil || state.Failures == nil {
		return invalid
	}
	st.hasState = true
	st.Failures = state.Failures
	for i := range st.Plugins {
		p := &st.Plugins[i]
		on, ok := state.Enabled[p.ID]
		if !ok || (p.Pending != nil || p.Removing != nil) && p.Enabled != on {
			return invalid
		}
		p.Enabled = on
		for _, r := range p.Resources {
			if r.LegacyID != 0 {
				flags, ok := state.Legacy[r.ID]
				if !ok {
					return invalid
				}
				v := st.Data[r.ID]
				v.LegacyEnabled, v.LegacySyncing = flags.Enabled, flags.Syncing
				st.Data[r.ID] = v
				delete(state.Legacy, r.ID)
			}
			for _, c := range clients {
				k := key(r.ID, c)
				if !state.Written[r.ID].Has(c) {
					delete(st.Written, k)
				} else if r.Kind == "skill" {
					st.Written[k] = skillReceipt(r, c)
				} else if st.Written[k].Binding == "" {
					return invalid
				}
			}
			delete(state.Written, r.ID)
		}
	}
	if len(state.Legacy)+len(state.Written) != 0 || !s.validReceipts(st) {
		return invalid
	}
	if state.Pending == nil {
		return nil
	}
	return s.recoverSwitch(st, state.Pending)
}

func skillReceipt(r Resource, c string) receipt {
	return receipt{ID: r.ID, Key: c + "/" + r.Name, Digest: linkReceipt(r.ID)}
}

func (s *Service) recoverSwitch(st *library, batch *switchBatch) error {
	newOwners := map[string]bool{}
	for _, on := range []bool{true, false} {
		for _, p := range st.Plugins {
			if p.Enabled != on {
				continue
			}
			for _, r := range p.Resources {
				pending, ok := batch.Links[r.ID]
				if !ok {
					continue
				}
				if r.Kind != "skill" || p.Pending != nil || p.Removing != nil || on && (!r.Selected || r.Pending != nil) {
					return errors.New("invalid_plugin_state")
				}
				delete(batch.Links, r.ID)
				for _, c := range clients {
					if !pending.Has(c) {
						continue
					}
					k := key(r.ID, c)
					rec := skillReceipt(r, c)
					plugin := p.ID
					if st.Schema == 4 {
						plugin = ""
					}
					cur, err := s.inspect(plugin, r, c)
					if err != nil {
						st.Failures[k] = "ioError"
						continue
					}
					if on && cur == rec.Digest {
						st.Written[k] = rec
						newOwners[rec.Key] = true
						delete(st.Failures, k)
					} else if !on && (cur == "" || newOwners[rec.Key]) {
						delete(st.Written, k)
						delete(st.Failures, k)
					}
				}
			}
		}
	}
	if len(batch.Links) != 0 || !s.validReceipts(st) {
		return errors.New("invalid_plugin_state")
	}
	if st.Schema == 4 {
		return nil
	}
	return s.saveSwitchState(st)
}
