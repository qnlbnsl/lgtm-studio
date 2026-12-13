package app

import (
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"golang.org/x/sys/windows"
)

// A Unix shell can set HOME to an unrelated checkout, drive, or network
// share. Consult the profile of the logged-in user for native operations.
func clientEnv(key string) string {
	if key != "HOME" {
		return os.Getenv(key)
	}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DEFAULT)
	if err != nil || !filepath.IsAbs(dir) {
		return ""
	}
	return dir
}
func openScreeningFile(path string) (*os.File, error) {
	f, err := platform.Open(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !platform.Private(f, info) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}
