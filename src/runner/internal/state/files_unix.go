//go:build !windows

package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func checkParent(path string, info os.FileInfo, uid uint32) error {
	owner := info.Sys().(*syscall.Stat_t).Uid
	trustedOwner := owner == uid || owner == 0
	safeMode := info.Mode().Perm()&0o022 == 0 ||
		(owner == 0 && info.Mode()&os.ModeSticky != 0)
	if !info.IsDir() {
		return fmt.Errorf("%w: %s", ErrParentUnsafe, path)
	}
	if !trustedOwner || !safeMode {
		return &RefusedFolder{Path: path, Permissions: info.Mode().Perm(), Reason: ErrParentUnsafe, Foreign: !trustedOwner}
	}
	return nil
}

func checkState(dir string, info os.FileInfo, uid uint32) error {
	if info.Mode().Perm()&0o077 != 0 {
		return &RefusedFolder{Path: dir, Permissions: info.Mode().Perm(), Reason: ErrFolderExposed}
	}
	if info.Sys().(*syscall.Stat_t).Uid != uid {
		return &RefusedFolder{Path: dir, Permissions: info.Mode().Perm(), Reason: ErrFolderNotOwned, Foreign: true}
	}

	return nil
}
func resolveParents(path string) (string, error) { return filepath.EvalSymlinks(path) }
func replaceFile(from, to string) error          { return os.Rename(from, to) }
func syncDirectory(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func validStateName(string) bool { return true }
