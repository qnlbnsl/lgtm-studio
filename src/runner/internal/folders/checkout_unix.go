//go:build unix

package folders

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// openFolderDirectoryAt resolves an absolute path from the root and a relative path from the
// open base directory, whose physical path is baseCanonical. The base stays open.
func openFolderDirectoryAt(ctx context.Context, base *os.File, baseCanonical, path string) (*os.File, string, error) {
	var fd int
	var err error
	var physical []string
	switch {
	case filepath.IsAbs(path):
		fd, err = unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	case base == nil || !filepath.IsAbs(baseCanonical):
		return nil, "", syscall.EINVAL
	default:
		fd, err = unix.FcntlInt(base.Fd(), unix.F_DUPFD_CLOEXEC, 0)
		if baseCanonical != "/" {
			physical = strings.Split(strings.TrimPrefix(baseCanonical, "/"), "/")
		}
	}
	if err != nil {
		return nil, "", err
	}
	defer func() {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
	}()

	pending := strings.Split(path, "/")
	links := 0
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		part := pending[0]
		pending = pending[1:]
		if part == "" || part == "." {
			continue
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
			var target [maxResolvedFolderBytes + 1]byte
			n, linkErr := unix.Readlinkat(fd, part, target[:])
			if linkErr == nil {
				links++
				if links > 40 {
					return nil, "", syscall.ELOOP
				}
				if n >= len(target) {
					return nil, "", syscall.ENAMETOOLONG
				}
				if target[0] == '/' {
					next, err = unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
					if err != nil {
						return nil, "", err
					}
					_ = unix.Close(fd)
					fd, physical = next, nil
				}
				pending = append(strings.Split(string(target[:n]), "/"), pending...)
				continue
			}
		}
		if err != nil {
			return nil, "", err
		}
		_ = unix.Close(fd)
		fd = next
		if part != ".." {
			physical = append(physical, part)
		} else if len(physical) > 0 {
			physical = physical[:len(physical)-1]
		}
	}

	if err := unix.Faccessat(fd, ".", unix.R_OK|unix.X_OK, unix.AT_EACCESS); err != nil {
		return nil, "", err
	}
	canonical := "/" + strings.Join(physical, "/")
	file := os.NewFile(uintptr(fd), canonical)
	fd = -1
	return file, canonical, nil
}

func folderWithin(parent, path string) bool {
	return path == parent || strings.HasPrefix(path, strings.TrimSuffix(parent, "/")+"/")
}

// relativeGitPath joins a Git path without folding a parent component before resolution.
func relativeGitPath(parent, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return strings.TrimSuffix(parent, "/") + "/" + path
}

// installedFolderGit checks each path component before following any links from it.
func installedFolderGit(checkout checkoutPaths) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			canonical := trustedGitExecutable(relativeGitPath(dir, "git"), checkout)
			if canonical == "" {
				continue
			}
			return canonical
		}
	}
	return ""
}

func trustedGitExecutable(entry string, checkout checkoutPaths) string {
	path := "/"
	if info, err := os.Lstat(path); err != nil || !trustedGitEntry(path, info) {
		return ""
	}
	pending := strings.Split(entry, "/")
	links := 0
	var info fs.FileInfo
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			path = filepath.Dir(path)
			continue
		}
		next := relativeGitPath(path, part)
		if folderWithin(checkout.root, next) || folderWithin(checkout.gitDir, next) || folderWithin(checkout.commonDir, next) {
			return ""
		}
		var err error
		info, err = os.Lstat(next)
		if err != nil {
			return ""
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			links++
			target, err := os.Readlink(next)
			if err != nil || links > 40 {
				return ""
			}
			if filepath.IsAbs(target) {
				path = "/"
			}
			pending = append(strings.Split(target, "/"), pending...)
			continue
		}
		if !trustedGitEntry(next, info) || len(pending) > 0 && !info.IsDir() {
			return ""
		}
		path = next
	}
	if info != nil && info.Mode().IsRegular() && unix.Faccessat(unix.AT_FDCWD, path, unix.X_OK, unix.AT_EACCESS) == nil {
		return path
	}
	return ""
}

func trustedGitEntry(path string, info fs.FileInfo) bool {
	if gitPathReadOnly(path) {
		return true
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0 && os.Geteuid() != 0 && info.Mode().Perm()&0o022 == 0 &&
		unix.Faccessat(unix.AT_FDCWD, path, unix.W_OK, unix.AT_EACCESS) == syscall.EACCES
}

func gitPathReadOnly(path string) bool {
	var info unix.Statfs_t
	// Both supported kernels use the low flag bit for a read-only mount.
	if err := unix.Statfs(path, &info); err != nil {
		return false
	}
	return info.Flags&1 != 0
}

// openAnchoredDirectory opens a canonical absolute directory without following any link,
// so that a folder found by discovery cannot be swapped for a link to another place.
func openAnchoredDirectory(ctx context.Context, path string) (int, error) {
	if !filepath.IsAbs(path) {
		return -1, errFolderUnreadable
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errFolderUnreadable
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "" {
			continue
		}
		next, err := openContainedDirectory(ctx, fd, part)
		_ = unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

// openContainedDirectory opens one directory entry below an open directory. A link, a
// parent component and anything other than a directory are refused; absence stays absence.
func openContainedDirectory(ctx context.Context, dirfd int, name string) (int, error) {
	if name == "." || name == ".." || ctx.Err() != nil {
		return -1, errFolderUnreadable
	}
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return -1, syscall.ENOENT
	}
	if err != nil {
		return -1, errFolderUnreadable
	}
	return fd, nil
}

func openRegularAt(dirfd int, name string, flags int) (*os.File, error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(dirfd, name, &stat, flags); err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil, syscall.ENOENT
		}
		return nil, errFolderUnreadable
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errFolderUnreadable
	}
	open := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOCTTY
	if flags&unix.AT_SYMLINK_NOFOLLOW != 0 {
		open |= unix.O_NOFOLLOW
	}
	fd, err := unix.Openat(dirfd, name, open, 0)
	if err != nil {
		return nil, errFolderUnreadable
	}
	return os.NewFile(uintptr(fd), ""), nil
}

// readFolderLink reads the target of a symbolic link below the roots without following it.
// An entry that is not a link gives errFolderNotLink.
func readFolderLink(ctx context.Context, roots []string, path string) (string, *unix.Stat_t, error) {
	parent, name, err := openContainedParent(ctx, roots, path)
	if err != nil {
		return "", nil, err
	}
	defer unix.Close(parent)
	var before, after unix.Stat_t
	if err := unix.Fstatat(parent, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return "", nil, syscall.ENOENT
		}
		return "", nil, errFolderUnreadable
	}
	if before.Mode&unix.S_IFMT != unix.S_IFLNK {
		return "", nil, errFolderNotLink
	}
	var target [maxResolvedFolderBytes + 1]byte
	n, err := unix.Readlinkat(parent, name, target[:])
	if err != nil || n >= len(target) || unix.Fstatat(parent, name, &after, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		!sameFolderFile(&before, &after) || !validGitPath(string(target[:n])) {
		return "", nil, errFolderUnreadable
	}
	return string(target[:n]), &before, nil
}

// removeCloneStage removes the temporary folder of a clone and reports whether it is gone. A path
// that is no folder of this user, such as a link put in its place, is left alone.
func removeCloneStage(stage string) bool {
	info, err := os.Lstat(stage)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || !info.IsDir() {
		return false
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if os.RemoveAll(stage) != nil {
		return false
	}
	_, err = os.Lstat(stage)
	return errors.Is(err, fs.ErrNotExist)
}

type folderStat = unix.Stat_t

const (
	noFollow      = unix.AT_SYMLINK_NOFOLLOW
	modeMask      = unix.S_IFMT
	directoryMode = unix.S_IFDIR
	regularMode   = unix.S_IFREG
	gitNull       = os.DevNull
)

func gitRoot(string) string             { return "/" }
func environmentKey(name string) string { return name }
func validStageName(name string) bool   { return filepath.IsLocal(name) }
func usableTypedPath(path string) bool  { return filepath.IsAbs(path) }
func statNanos(ts unix.Timespec) int64  { return unix.TimespecToNsec(ts) }
func statAt(fd int, name string, stat *folderStat, flags int) error {
	return unix.Fstatat(fd, name, stat, flags)
}
func statHandle(fd int, stat *folderStat) error { return unix.Fstat(fd, stat) }
func closeHandle(fd int) error                  { return unix.Close(fd) }
func duplicateHandle(fd uintptr) (int, error)   { return unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 0) }
func parentDirectory(_ context.Context, dir *os.File, _ string) (int, error) {
	return unix.Openat(int(dir.Fd()), "..", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
}
func accessDirectory(dir *os.File, write bool) error {
	if write {
		return unix.Faccessat(int(dir.Fd()), ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS)
	}
	return unix.Faccessat(int(dir.Fd()), ".", unix.R_OK|unix.X_OK, unix.AT_EACCESS)
}
func createCloneStage(fd int, name string) error         { return unix.Mkdirat(fd, name, 0o700) }
func restoreCloneStage(fd int, name, stage string) error { return unix.Renameat(fd, name, fd, stage) }
func syncRepositoryDirectory(dir *os.File) error         { return dir.Sync() }
func privateSnapshot(base string) (string, error)        { return os.MkdirTemp(base, "lgtm-checkout-") }

func runGitCommand(cmd *exec.Cmd, session bool) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: !session, Setsid: session}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return os.ErrProcessDone
		}
		return nil
	}
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

// FindGit returns the resolved absolute path of the Git program on the runner's search path, or
// an empty string.
func FindGit() string {
	path, err := exec.LookPath("git")
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}
