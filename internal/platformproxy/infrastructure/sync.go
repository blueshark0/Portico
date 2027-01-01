package infrastructure

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

func (m *ClaudeManager) ProxyConfigRevision() (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return proxyConfigRevision(m.settingsPath, m.stateStore.path)
}

func (m *CodexManager) ProxyConfigRevision() (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return proxyConfigRevision(m.configPath, m.authPath, m.stateStore.path)
}

func (m *GeminiManager) ProxyConfigRevision() (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return proxyConfigRevision(m.settingsPath, m.stateStore.path)
}

func proxyConfigRevision(paths ...func() (string, error)) (string, error) {
	sum := sha256.New()
	for _, resolve := range paths {
		path, err := resolve()
		if err != nil {
			return "", err
		}
		parent, err := os.Lstat(filepath.Dir(path))
		if err == nil && !parent.IsDir() || err != nil && !os.IsNotExist(err) {
			return "", ErrEntryConflict
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			sum.Write([]byte{0})
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return "", ErrEntryConflict
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if filepath.Ext(path) == ".json" && validateJSONObject(data) != nil {
			return "", ErrEntryConflict
		}
		part := sha256.Sum256(data)
		sum.Write([]byte{1})
		sum.Write(part[:])
	}
	return fmt.Sprintf("%x", sum.Sum(nil)), nil
}
