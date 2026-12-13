package app

import (
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

func makeWorkspace(path string) error {
	if !platform.TrustedPath(filepath.Dir(path)) {
		return os.ErrPermission
	}
	return platform.Mkdir(path)
}

func privateWorkspace(path string, info os.FileInfo) bool {
	return platform.TrustedPath(path) && platform.PrivatePath(path, info)
}
