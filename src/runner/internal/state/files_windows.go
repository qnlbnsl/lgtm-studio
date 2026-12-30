package state

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"golang.org/x/sys/windows"
)

func checkState(dir string, info os.FileInfo, _ uint32) error {
	if !platform.PrivatePath(dir, info) {
		return &RefusedFolder{Path: dir, Reason: ErrFolderExposed}
	}
	return nil
}

func resolveParents(path string) (string, error) {
	// Keep the original spelling so an ancestor junction cannot disappear
	// from the walk through EvalSymlinks.
	if !filepath.IsAbs(path) {
		return "", ErrParentUnsafe
	}
	return path, nil
}

func checkParent(path string, info os.FileInfo, _ uint32) error {
	if !info.IsDir() || !platform.TrustedParent(path) {
		return &RefusedFolder{Path: path, Reason: ErrParentUnsafe}
	}
	return nil
}

func replaceFile(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH|windows.MOVEFILE_REPLACE_EXISTING)
}

// Windows has no directory fsync. File contents are flushed before
// publication and replacement uses MOVEFILE_WRITE_THROUGH.
func syncDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrNotAFolder
	}
	return nil
}

func validStateName(name string) bool {
	lower := strings.ToLower(name)
	return lower != LockFile && lower != StoreFile && !strings.HasPrefix(lower, TempPrefix) &&
		!strings.ContainsAny(name, "/:") && strings.TrimRight(name, ". ") == name
}
