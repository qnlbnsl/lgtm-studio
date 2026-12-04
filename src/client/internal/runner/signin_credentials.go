package runner

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	credentialPrefix = "credentials-"
	credentialSuffix = ".json"
	revokedThrough   = "revoked-through"
)

// Fetches and revocations share this lock. The revocation marker survives a restart, so a
// delayed fetch can never re-create a removed revision.
var platformCredentialsMu sync.Mutex

func openPlatformCredentials(state, id string) (*os.File, error) {
	if !validSignInID(id) || !filepath.IsAbs(state) || filepath.Clean(state) != state {
		return nil, errHarnessHome
	}
	const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open(state, dirFlags, 0)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{codexSignInsName, claudeHarness, id} {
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
	return os.NewFile(uintptr(fd), filepath.Join(state, codexSignInsName, claudeHarness, id)), nil
}

func readCredentialCache(dir *os.File, name string, limit int64) ([]byte, error) {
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

func writeCredentialCache(dir *os.File, name string, data []byte) error {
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

func revokedCredentialRevision(dir *os.File) (uint64, error) {
	data, err := readCredentialCache(dir, revokedThrough, 20)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(string(data), 10, 64)
}

func cachePlatformCredentials(state, id string, revision uint64, data []byte) (string, error) {
	platformCredentialsMu.Lock()
	defer platformCredentialsMu.Unlock()
	dir, err := openPlatformCredentials(state, id)
	if err != nil {
		return "", acpSetupFailed
	}
	defer dir.Close()
	revoked, err := revokedCredentialRevision(dir)
	if err != nil {
		return "", acpSetupFailed
	}
	if revision <= revoked {
		return "", acpSignedOut
	}
	if len(data) == 0 {
		return "", nil
	}
	name := credentialPrefix + strconv.FormatUint(revision, 10) + credentialSuffix
	switch current, err := readCredentialCache(dir, name, platformFileLimit); {
	case err == nil && bytes.Equal(current, data):
	case errors.Is(err, os.ErrNotExist):
		if writeCredentialCache(dir, name, data) != nil {
			return "", acpSetupFailed
		}
	default:
		return "", acpSetupFailed
	}
	return filepath.Join(dir.Name(), name), nil
}

// DeleteSignInCredentials removes cached files and partial writes of the revoked revisions.
// Each newer revision has its own filename, so a delayed command cannot remove a new secret.
func (r *Runner) DeleteSignInCredentials(request *linkv1.DeleteSignInCredentials) linkv1.CommandOutcome {
	if request.GetHarness() != claudeHarness && request.GetHarness() != antigravityHarness || !validSignInID(request.GetSignInId()) || request.GetThroughRevision() == 0 {
		return actionFailed
	}
	if deletePlatformCredentials(r.opts.StateDir, request.GetSignInId(), request.GetThroughRevision()) != nil {
		return actionFailed
	}
	if request.GetHarness() == antigravityHarness && r.revokeAntigravityCopies(request.GetSignInId(), request.GetThroughRevision()) != nil {
		return actionFailed
	}
	return actionDone
}

func deletePlatformCredentials(state, id string, through uint64) error {
	platformCredentialsMu.Lock()
	defer platformCredentialsMu.Unlock()
	dir, err := openPlatformCredentials(state, id)
	if err != nil {
		return err
	}
	defer dir.Close()
	revoked, err := revokedCredentialRevision(dir)
	if err != nil {
		return err
	}
	if through > revoked {
		if err := writeCredentialCache(dir, revokedThrough, []byte(strconv.FormatUint(through, 10))); err != nil {
			return err
		}
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
			name = strings.TrimSuffix(name[1:], ".tmp")
		}
		number, ok := strings.CutPrefix(name, credentialPrefix)
		if !ok {
			continue
		}
		number, ok = strings.CutSuffix(number, credentialSuffix)
		revision, err := strconv.ParseUint(number, 10, 64)
		if !ok || err != nil || revision > max(through, revoked) {
			continue
		}
		if err := unix.Unlinkat(int(dir.Fd()), entry.Name(), 0); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return dir.Sync()
}
