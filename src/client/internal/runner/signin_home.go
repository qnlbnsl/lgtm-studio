package runner

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	"golang.org/x/sys/unix"
)

// openSignInHome opens the private directory assigned to one harness account.
// Walk each component relative to its parent descriptor so that a symlink
// cannot redirect account data into another home.
func openSignInHome(state, harness, id string) (*os.File, error) {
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
	return os.NewFile(uintptr(fd), filepath.Join(state, codexSignInsName, harness, id)), nil
}

func signInHome(state, harness, id string) (string, error) {
	dir, err := openSignInHome(state, harness, id)
	if err != nil {
		return "", err
	}
	return dir.Name(), dir.Close()
}
