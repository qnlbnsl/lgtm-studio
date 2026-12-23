package diagnostics

import (
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// os.Root confines opens and the held file must match the leaf checked below.
const noFollow = 0

func openSafeAppend(root *os.Root, path string) (*os.File, error) {
	if !filepath.IsLocal(path) {
		return nil, os.ErrInvalid
	}
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() || !platform.PrivatePath(filepath.Join(root.Name(), dir), info) {
			return nil, os.ErrPermission
		}
	}
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	leaf, e := root.Lstat(path)
	info, err := f.Stat()
	if e != nil || err != nil || !leaf.Mode().IsRegular() || !os.SameFile(leaf, info) || !platform.Private(f, info) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}
