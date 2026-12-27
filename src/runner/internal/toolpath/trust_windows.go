package toolpath

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// Windows uses access lists. A Unix group must never make a path trusted.
func loadSystemAccounts() accountBook { return accountBook{} }
func walkTrusted(path string, _ trustPolicy) bool {
	if !platform.TrustedPath(path) {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		path = filepath.Dir(path)
	}
	for {
		if _, err := os.Lstat(filepath.Join(path, ".git")); !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if path == filepath.Dir(path) {
			return true
		}
		path = filepath.Dir(path)
	}
}
