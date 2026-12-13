//go:build linux || darwin

package runner

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const promotionDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW

// Follow no links, including between checking a directory and publishing a
// replacement. A repository nested under this checkout belongs to someone else.
func promotionParent(root *os.File, path string, create bool) (*os.File, error) {
	if !validPromotionPath(path) {
		return nil, errPromotionConflict
	}
	fd, err := unix.Openat(int(root.Fd()), ".", promotionDirFlags, 0)
	if err != nil {
		return nil, err
	}
	for part := range strings.SplitSeq(filepath.Dir(path), "/") {
		if part == "." {
			break
		}
		next, err := unix.Openat(fd, part, promotionDirFlags, 0)
		if create && errors.Is(err, os.ErrNotExist) {
			if err = unix.Mkdirat(fd, part, 0o755); err == nil {
				err = unix.Fsync(fd)
			}
			if err == nil {
				next, err = unix.Openat(fd, part, promotionDirFlags, 0)
			}
		}
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
		var stat unix.Stat_t
		if !errors.Is(unix.Fstatat(fd, ".git", &stat, unix.AT_SYMLINK_NOFOLLOW), os.ErrNotExist) {
			unix.Close(fd)
			return nil, errPromotionConflict
		}
	}
	return os.NewFile(uintptr(fd), filepath.Dir(path)), nil
}

func readPromotionFile(root *os.File, path string, limit int64) ([]byte, os.FileMode, error) {
	parent, err := promotionParent(root, path, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer parent.Close()
	return readPromotionEntry(parent, filepath.Base(path), limit)
}

func readPromotionEntry(parent *os.File, name string, limit int64) ([]byte, os.FileMode, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var st, after unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 ||
		st.Mode&0o777 == 0 || st.Mode&0o7000 != 0 || st.Size > limit || st.Size < 0 {
		return nil, 0, errPromotionConflict
	}
	data, err := io.ReadAll(io.LimitReader(file, st.Size+1))
	if err != nil || int64(len(data)) != st.Size || unix.Fstat(fd, &after) != nil ||
		after.Ctim != st.Ctim || after.Mtim != st.Mtim || after.Nlink != 1 {
		return nil, 0, errPromotionConflict
	}
	return data, os.FileMode(st.Mode).Perm(), nil
}

// publish uses an exclusive rename for a creation or deletion and an atomic
// exchange for a replacement. If another writer wins the race, inspect the
// displaced file before unlinking it. Restore it or keep both on a second race.
func (edit promotionEdit) publish(root *os.File) error {
	parent, err := promotionParent(root, edit.Path, edit.AfterMode != 0)
	if err != nil {
		return err
	}
	defer parent.Close()
	fd := int(parent.Fd())
	name := filepath.Base(edit.Path)
	temp := ".lgtm-promotion-" + rand.Text()
	if edit.AfterMode != 0 {
		if err := edit.prepare(fd, temp); err != nil {
			return err
		}
		err = renamePromotion(fd, temp, name, edit.BeforeMode != 0)
		if err != nil {
			_ = unix.Unlinkat(fd, temp, 0)
			return err
		}
		if edit.BeforeMode == 0 {
			return parent.Sync()
		}
	} else if err := renamePromotion(fd, name, temp, false); err != nil {
		return err
	}

	data, mode, err := readPromotionEntry(parent, temp, promotionFileLimit)
	if err != nil || mode != edit.BeforeMode || !bytes.Equal(data, edit.Before) {
		if edit.AfterMode == 0 {
			_ = renamePromotion(fd, temp, name, false)
		} else if edit.matchesEntry(parent, name) && renamePromotion(fd, temp, name, true) == nil {
			if edit.matchesEntry(parent, temp) {
				_ = unix.Unlinkat(fd, temp, 0)
			}
		}
		_ = parent.Sync()
		return errPromotionConflict
	}
	if err := unix.Unlinkat(fd, temp, 0); err != nil {
		return err
	}
	return parent.Sync()
}

func (edit promotionEdit) matchesEntry(parent *os.File, name string) bool {
	data, mode, err := readPromotionEntry(parent, name, promotionFileLimit)
	return err == nil && mode == edit.AfterMode && bytes.Equal(data, edit.After)
}

func (edit promotionEdit) prepare(dir int, temp string) error {
	fd, err := unix.Openat(dir, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), temp)
	if _, err = file.Write(edit.After); err == nil {
		err = file.Chmod(edit.AfterMode)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = unix.Unlinkat(dir, temp, 0)
	}
	return err
}
