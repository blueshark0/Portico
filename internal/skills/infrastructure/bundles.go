package infrastructure

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"

	d "portico/internal/skills/domain"
)

type BundleStore struct{ Root string }

var ErrInvalidSnapshot = errors.New("invalid_skill_snapshot")

var bundleDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ValidBundleDigest(digest string) bool {
	return bundleDigest.MatchString(digest)
}

func verifiedBundle(dir, digest string) (d.Bundle, error) {
	b, err := readBundle(dir, &budget{})
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	if _, ok := b["SKILL.md"]; !ok || b.Digest() != digest {
		return nil, ErrInvalidSnapshot
	}
	return b, nil
}

func (s BundleStore) Load(digest string) (d.Bundle, error) {
	if !ValidBundleDigest(digest) {
		return nil, ErrInvalidSnapshot
	}
	dir, err := safePath(s.Root, "plugins/bundles/"+digest)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return verifiedBundle(dir, digest)
}

func (s BundleStore) Save(b d.Bundle) (string, error) {
	if _, ok := b["SKILL.md"]; !ok {
		return "", ErrInvalidSnapshot
	}
	dir := s.Root
	for _, part := range []string{"plugins", "bundles"} {
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return "", ErrInvalidSnapshot
		}
	}
	digest := b.Digest()
	dest := filepath.Join(dir, digest)
	if _, err := os.Lstat(dest); err == nil {
		_, err = s.Load(digest)
		return digest, err
	} else if !os.IsNotExist(err) {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, ".bundle-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err = writeBundle(tmp, b); err != nil {
		return "", err
	}
	if _, err = verifiedBundle(tmp, digest); err != nil {
		return "", err
	}
	if err = os.Rename(tmp, dest); err != nil {
		return "", err
	}
	return digest, nil
}

func (s BundleStore) Prune(keep map[string]bool) error {
	dir, err := safePath(s.Root, "plugins/bundles")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var failures error
	for _, entry := range entries {
		digest := entry.Name()
		if !entry.IsDir() || keep[digest] || !ValidBundleDigest(digest) {
			continue
		}
		if _, err := s.Load(digest); err != nil {
			continue
		}
		failures = errors.Join(failures, os.RemoveAll(filepath.Join(dir, digest)))
	}
	return failures
}
