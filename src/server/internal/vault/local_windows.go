package vault

import (
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

const localReadFlags = os.O_RDONLY

func makeLocalDir(path string) error {
	if !platform.TrustedPath(filepath.Dir(path)) {
		return os.ErrPermission
	}
	return platform.Mkdir(path)
}

func privateLocalDir(path string, info os.FileInfo) bool {
	return platform.TrustedPath(path) && platform.PrivatePath(path, info)
}

func privateLocalFile(file *os.File, info os.FileInfo) bool {
	return platform.Private(file, info)
}
