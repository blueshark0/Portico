package application

import "errors"

var (
	ErrRemoteSnapshotNotFound   = errors.New("sync_not_found")
	ErrSnapshotFromNewerVersion = errors.New("sync_newer_version")
	ErrStale                    = errors.New("sync_stale")
	ErrEmpty                    = errors.New("sync_empty")
	ErrInvalid                  = errors.New("sync_invalid")
	ErrOversize                 = errors.New("sync_oversize")
	ErrPassphrase               = errors.New("sync_passphrase")
	ErrConcurrent               = errors.New("sync_concurrent")
	ErrConflict                 = errors.New("sync_conflict")
)
