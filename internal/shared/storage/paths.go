package storage

import (
	"os"
	"path/filepath"
)

const appDirName = ".portico"

func AppDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, appDirName), nil
}

func AppDataPath(name string) (string, error) {
	dir, err := AppDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}
