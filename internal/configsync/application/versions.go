package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	d "portico/internal/configsync/domain"
	"portico/internal/shared/storage"
)

const (
	archivePrefix  = "portico.config.v3."
	archiveSuffix  = ".enc.json"
	archiveTime    = "20060102T150405.000000000Z"
	rollbackPrefix = "rollback-"

	checksumSuffixLen = 1 + 2*sha256.Size
)

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func legacyVersionID(name string, data []byte) string {
	return name + "." + checksum(data)
}

func archiveID(prefix string, at time.Time, data []byte) string {
	return prefix + at.UTC().Format(archiveTime) + "." + checksum(data) + archiveSuffix
}

func archiveMeta(name, prefix string) (d.RemoteSnapshotMeta, bool) {
	base, ok := strings.CutPrefix(name, prefix)
	if !ok || !strings.HasSuffix(base, archiveSuffix) {
		return d.RemoteSnapshotMeta{}, false
	}
	base = strings.TrimSuffix(base, archiveSuffix)
	if len(base) != len(archiveTime)+checksumSuffixLen || base[len(archiveTime)] != '.' {
		return d.RemoteSnapshotMeta{}, false
	}
	stamp := base[:len(archiveTime)]
	at, err := time.Parse(archiveTime, stamp)
	if err != nil || stamp != at.Format(archiveTime) {
		return d.RemoteSnapshotMeta{}, false
	}
	if _, err = hex.DecodeString(base[len(archiveTime)+1:]); err != nil {
		return d.RemoteSnapshotMeta{}, false
	}
	return d.RemoteSnapshotMeta{Exists: true, ID: name, UpdatedAt: at.Format(time.RFC3339Nano), SchemaVersion: d.SchemaVersion}, true
}

func sortVersions(versions []d.RemoteSnapshotMeta) {
	slices.SortFunc(versions, func(a, b d.RemoteSnapshotMeta) int {
		first, _ := time.Parse(time.RFC3339Nano, a.UpdatedAt)
		second, _ := time.Parse(time.RFC3339Nano, b.UpdatedAt)
		if diff := second.Compare(first); diff != 0 {
			return diff
		}
		if a.SchemaVersion != b.SchemaVersion {
			return b.SchemaVersion - a.SchemaVersion
		}
		return strings.Compare(b.ID, a.ID)
	})
}

func (s *Service) ListSnapshots(ctx context.Context, local bool) ([]d.RemoteSnapshotMeta, error) {
	if local {
		return s.localVersions()
	}
	settings, err := s.GetSyncSettings(ctx)
	if err != nil {
		return nil, err
	}
	if err = validateConnectionSettings(settings); err != nil {
		return nil, err
	}
	return s.remoteVersions(ctx, settings)
}

func (s *Service) remoteVersions(ctx context.Context, settings d.SyncSettings) ([]d.RemoteSnapshotMeta, error) {
	names, err := s.remote.List(ctx, settings)
	if err != nil {
		return nil, err
	}
	versions := []d.RemoteSnapshotMeta{}
	var invalid error
	for _, name := range names {
		if meta, ok := archiveMeta(name, archivePrefix); ok {
			versions = append(versions, meta)
			continue
		}
		var expectedSchema int
		switch name {
		case d.LegacyRemoteSnapshotFileV1:
			expectedSchema = d.LegacySchemaVersionV1
		case d.LegacyRemoteSnapshotFileV2:
			expectedSchema = d.LegacySchemaVersionV2
		default:
			continue
		}
		data, err := s.remote.Download(ctx, settings, name)
		if err != nil {
			return nil, err
		}
		meta, err := ReadEnvelopeMeta(data)
		if err != nil || meta.SchemaVersion != expectedSchema {
			invalid = ErrInvalid
			continue
		}
		meta.ID = legacyVersionID(name, data)
		versions = append(versions, meta)
	}
	if len(versions) == 0 && invalid != nil {
		return nil, invalid
	}
	sortVersions(versions)
	return versions, nil
}

func (s *Service) localVersions() ([]d.RemoteSnapshotMeta, error) {
	entries, err := os.ReadDir(s.rollbackDir)
	if errors.Is(err, os.ErrNotExist) {
		return []d.RemoteSnapshotMeta{}, nil
	}
	if err != nil {
		return nil, err
	}
	versions := []d.RemoteSnapshotMeta{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		if meta, ok := archiveMeta(name, rollbackPrefix); ok {
			versions = append(versions, meta)
			continue
		}
		if !isLegacyRollback(name) {
			continue
		}
		data, err := s.readRollback(name)
		if err != nil {
			continue
		}
		meta, err := ReadEnvelopeMeta(data)
		if err != nil {
			continue
		}
		meta.ID = legacyVersionID(name, data)
		versions = append(versions, meta)
	}
	sortVersions(versions)
	return versions, nil
}

func isLegacyRollback(name string) bool {
	const layout = "rollback-20060102-150405.enc.json"
	at, err := time.Parse(layout, name)
	return err == nil && name == at.Format(layout)
}

func (s *Service) readRollback(name string) ([]byte, error) {
	if _, ok := archiveMeta(name, rollbackPrefix); !ok && !isLegacyRollback(name) {
		return nil, ErrInvalid
	}
	root, err := os.OpenRoot(s.rollbackDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrInvalid
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, d.MaxSnapshotBytes+1))
	if len(data) > d.MaxSnapshotBytes {
		return nil, ErrOversize
	}
	return data, err
}

func (s *Service) saveRollback(snapshot d.ConfigSnapshot, passphrase string) (string, error) {
	at := s.now()
	payload, _, err := EncryptSnapshot(snapshot, passphrase, s.deviceName(), s.appVersion, at)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(s.rollbackDir, 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(s.rollbackDir); err != nil || !info.IsDir() {
		return "", ErrInvalid
	}
	name := archiveID(rollbackPrefix, at, payload)
	err = storage.AtomicWriteFile(filepath.Join(s.rollbackDir, name), payload, 0600)
	return name, err
}

func (s *Service) readVersion(ctx context.Context, settings d.SyncSettings, version d.RemoteSnapshotMeta, local bool) ([]byte, d.RemoteSnapshotMeta, error) {
	name := version.ID
	prefix := archivePrefix
	if local {
		prefix = rollbackPrefix
	}
	legacy := version.SchemaVersion < 3
	if legacy {
		if len(name) < checksumSuffixLen {
			return nil, d.RemoteSnapshotMeta{}, ErrInvalid
		}
		name = name[:len(name)-checksumSuffixLen]
	}
	var data []byte
	var err error
	if local {
		data, err = s.readRollback(name)
	} else {
		data, err = s.remote.Download(ctx, settings, name)
	}
	if err != nil {
		return nil, d.RemoteSnapshotMeta{}, err
	}
	meta, err := ReadEnvelopeMeta(data)
	if err != nil {
		return nil, d.RemoteSnapshotMeta{}, err
	}
	if meta.SchemaVersion != version.SchemaVersion {
		return nil, d.RemoteSnapshotMeta{}, ErrStale
	}
	at, _ := time.Parse(time.RFC3339Nano, meta.UpdatedAt)
	if legacy {
		meta.ID = legacyVersionID(name, data)
	} else {
		meta.ID = archiveID(prefix, at, data)
	}
	if meta.ID != version.ID {
		return nil, d.RemoteSnapshotMeta{}, ErrStale
	}
	return data, meta, nil
}

func selectVersion(versions []d.RemoteSnapshotMeta, id string) (d.RemoteSnapshotMeta, error) {
	if id == "" && len(versions) > 0 {
		return versions[0], nil
	}
	for _, v := range versions {
		if v.ID == id {
			return v, nil
		}
	}
	return d.RemoteSnapshotMeta{}, ErrRemoteSnapshotNotFound
}

func (s *Service) upload(ctx context.Context, settings d.SyncSettings, snapshot d.ConfigSnapshot, latest d.RemoteSnapshotMeta) (d.RemoteSnapshotMeta, error) {
	now := s.now().UTC()
	if latest.Exists {
		t, err := time.Parse(time.RFC3339Nano, latest.UpdatedAt)
		if err != nil {
			return d.RemoteSnapshotMeta{}, ErrInvalid
		}
		if !now.After(t) {
			now = t.Add(time.Nanosecond)
		}
	}
	payload, meta, err := EncryptSnapshot(snapshot, settings.SyncPassphrase, s.deviceName(), s.appVersion, now)
	if err != nil {
		return d.RemoteSnapshotMeta{}, err
	}
	meta.ID = archiveID(archivePrefix, now, payload)
	versions, err := s.remoteVersions(ctx, settings)
	if err != nil {
		return d.RemoteSnapshotMeta{}, err
	}
	if headID(versions) != latest.ID {
		return d.RemoteSnapshotMeta{}, ErrStale
	}
	if err = s.remote.Upload(ctx, settings, meta.ID, payload); err != nil {
		return d.RemoteSnapshotMeta{}, err
	}
	saved, err := s.remote.Download(ctx, settings, meta.ID)
	if err != nil {
		return d.RemoteSnapshotMeta{}, fmt.Errorf("sync_verify: %w", err)
	}
	if !slices.Equal(saved, payload) {
		return d.RemoteSnapshotMeta{}, ErrInvalid
	}
	versions, err = s.remoteVersions(ctx, settings)
	if err != nil {
		return d.RemoteSnapshotMeta{}, fmt.Errorf("sync_verify: %w", err)
	}
	if !slices.ContainsFunc(versions, func(v d.RemoteSnapshotMeta) bool { return v.ID == meta.ID }) {
		return d.RemoteSnapshotMeta{}, errors.New("sync_verify")
	}
	if headID(versions) != meta.ID || headID(versions[1:]) != latest.ID {
		return d.RemoteSnapshotMeta{}, ErrConcurrent
	}
	return meta, nil
}

func headID(versions []d.RemoteSnapshotMeta) string {
	if len(versions) == 0 {
		return ""
	}
	return versions[0].ID
}
