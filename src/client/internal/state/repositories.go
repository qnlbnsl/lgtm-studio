package state

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

// RememberRepository stores the resolved checkout in the client's private state folder.
func RememberRepository(dir, path string) error {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrBadName
	}
	return WriteAtomic(dir, savedRepositoryName(path), []byte(path))
}

// RepositorySaved checks for an exact match to a resolved checkout in the private state folder.
func RepositorySaved(dir, path string) bool {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(path) {
		return false
	}
	saved, err := os.ReadFile(filepath.Join(dir, savedRepositoryName(path)))
	return err == nil && string(saved) == path
}

func savedRepositoryName(path string) string {
	return fmt.Sprintf("saved-repository-%x", sha256.Sum256([]byte(path)))
}
