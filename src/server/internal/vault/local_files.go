package vault

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/userkey"
)

// The enclosing data folder is private to the server. Keep all record I/O
// relative to one open directory, including atomic replacement and deletion.
func openLocalDir(dir string, initialize bool) (*os.Root, error) {
	if !filepath.IsAbs(dir) {
		return nil, ErrLocalDamaged
	}
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) && initialize {
		if makeLocalDir(dir) != nil {
			return nil, ErrLocalDamaged
		}
		if runtime.GOOS != "windows" {
			parent, err := os.Open(filepath.Dir(dir))
			if err != nil || errors.Join(parent.Sync(), parent.Close()) != nil {
				return nil, ErrLocalDamaged
			}
		}
		info, err = os.Lstat(dir)
	}
	if err != nil || !info.IsDir() || !privateLocalDir(dir, info) {
		return nil, ErrLocalDamaged
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ErrLocalDamaged
	}
	if !sameLocalDir(root, info) {
		_ = root.Close()
		return nil, ErrLocalDamaged
	}
	return root, nil
}

func sameLocalDir(root *os.Root, info os.FileInfo) bool {
	opened, err := root.Stat(".")
	return err == nil && os.SameFile(info, opened)
}

func (l *Local) emptyDir() bool {
	dir, err := l.root.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	_, err = dir.Readdirnames(1)
	return errors.Is(err, io.EOF)
}

// Recheck the directory after the key provider returns. A prompt can
// outlive a directory move. Even one account, key file or unknown entry
// prevents the retry, including a Windows key that failed to decrypt.
func (l *Local) onlyPending(header []byte, stage string) bool {
	info, err := os.Lstat(l.root.Name())
	if err != nil || !sameLocalDir(l.root, info) || !privateLocalDir(l.root.Name(), info) {
		return false
	}
	dir, err := l.root.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	names, err := dir.Readdirnames(3)
	if err != nil || !slices.Contains(names, localPending) {
		return false
	}
	if stage != "" {
		if len(names) != 2 || !slices.Contains(names, stage) {
			return false
		}
		if _, found, err := l.readFile(stage, userkey.MaxBlobSize); err != nil || !found {
			return false
		}
	} else if len(names) != 1 {
		return false
	}
	pending, found, err := l.readFile(localPending, localHeaderBytes)
	return err == nil && found && bytes.Equal(pending, header)
}

func (l *Local) syncDir() error {
	// Windows cannot flush directory handles. Each file is flushed before
	// publication and inherits access control from the private data folder.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := l.root.Open(".")
	if err != nil || errors.Join(dir.Sync(), dir.Close()) != nil {
		return ErrLocalDamaged
	}
	return nil
}

func (l *Local) readFile(path string, limit int) ([]byte, bool, error) {
	info, err := l.root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, false, ErrLocalDamaged
	}
	file, err := l.root.OpenFile(path, localReadFlags, 0)
	if err != nil {
		return nil, false, ErrLocalDamaged
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !privateLocalFile(file, opened) {
		return nil, false, ErrLocalDamaged
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, false, ErrLocalDamaged
	}
	return data, true, nil
}

// writeNew creates and syncs a private staging file. The caller publishes it
// only after a successful close and then syncs the directory.
func (l *Local) writeNew(path string, data []byte) error {
	f, err := l.root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ErrLocalDamaged
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		_ = l.root.Remove(path)
		return ErrLocalDamaged
	}
	return nil
}
