package link

import (
	"os"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

func prepareRepositoryRoot(path string, _ os.FileMode) string {
	if err := platform.Mkdir(path); err != nil && !os.IsExist(err) {
		return ""
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !platform.PrivatePath(path, info) || !platform.TrustedPath(path) {
		return ""
	}
	return path
}
