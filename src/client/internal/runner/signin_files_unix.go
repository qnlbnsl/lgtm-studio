//go:build !windows

package runner

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

type unixCredentialDirectory struct{ *os.File }

// openSignInHome opens the private directory assigned to one harness account.
// Walk each component relative to its parent descriptor so that a symlink
// cannot redirect account data into another home.
func openSignInHome(state, harness, id string) (credentialDirectory, error) {
	if !registryhome.ValidID(harness) || !validSignInID(id) || !filepath.IsAbs(state) || filepath.Clean(state) != state {
		return nil, errHarnessHome
	}
	const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open(state, dirFlags, 0)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{codexSignInsName, harness, id} {
		if err := unix.Mkdirat(fd, name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			_ = unix.Close(fd)
			return nil, err
		}
		next, err := unix.Openat(fd, name, dirFlags, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		var stat unix.Stat_t
		if unix.Fstat(next, &stat) != nil || stat.Mode&0o777 != 0o700 || int(stat.Uid) != os.Geteuid() {
			_ = unix.Close(next)
			return nil, errHarnessHome
		}
		fd = next
	}
	return unixCredentialDirectory{os.NewFile(uintptr(fd), filepath.Join(state, codexSignInsName, harness, id))}, nil
}

// openAntigravityPath traverses each component with links disabled, including the final
// credential folder. Both the terminal capture and the explicit import use this path.
func openAntigravityPath(path string) (credentialDirectory, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errHarnessHome
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		next, err := unix.Openat(fd, part, flags, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return unixCredentialDirectory{os.NewFile(uintptr(fd), path)}, nil
}

func (dir unixCredentialDirectory) read(name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > limit {
		return nil, errHarnessHome
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, errHarnessHome
	}
	return data, err
}

func (dir unixCredentialDirectory) write(name string, data []byte) error {
	parent := int(dir.Fd())
	temp := "." + name + ".tmp"
	if err := unix.Unlinkat(parent, temp, 0); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fd, err := unix.Openat(parent, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(parent, temp, 0)
	file := os.NewFile(uintptr(fd), temp)
	_, err = file.Write(data)
	if err == nil {
		err = file.Chmod(0o600)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := unix.Renameat(parent, temp, parent, name); err != nil {
		return err
	}
	return dir.Sync()
}

func (dir unixCredentialDirectory) remove(name string) error {
	return unix.Unlinkat(int(dir.Fd()), name, 0)
}
