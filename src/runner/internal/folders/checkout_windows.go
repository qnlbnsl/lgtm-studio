package folders

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winfile"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winjob"
	"golang.org/x/sys/windows"
)

// These type bits also go into the persisted Git identity.
const (
	directoryMode = 0o040000
	regularMode   = 0o100000
	modeMask      = 0o170000
	noFollow      = 1
	gitNull       = "/dev/null" // Git for Windows recognizes this path.
)

type folderStat struct {
	Dev, Ino   uint64
	Mode       uint32
	Size       int64
	Mtim, Ctim windows.Filetime
}

func statNanos(ts windows.Filetime) int64 { return ts.Nanoseconds() }

func statHandle(fd int, stat *folderStat) error {
	h := windows.Handle(fd)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errFolderUnreadable
	}
	// FILE_BASIC_INFO includes the change time, unlike GetFileInformationByHandle.
	var basic struct {
		created, accessed, written, changed windows.Filetime
		attributes, padding                 uint32
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return err
	}
	*stat = folderStat{
		Dev:  uint64(info.VolumeSerialNumber),
		Ino:  uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
		Mode: regularMode, Size: int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow),
		Mtim: basic.written, Ctim: basic.changed,
	}
	if stat.Ino == 0 {
		return errFolderUnreadable
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		stat.Mode = directoryMode
	}
	return nil
}

func statAt(fd int, name string, stat *folderStat, _ int) error {
	// Even the two-component probes (info/alternates and child/.git) open
	// each directory separately, so a junction can never redirect the lookup.
	if first, rest, ok := strings.Cut(name, "/"); ok {
		dir, err := winfile.OpenAt(windows.Handle(fd), first, windows.FILE_TRAVERSE, windows.FILE_DIRECTORY_FILE)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(dir)
		return statAt(int(dir), rest, stat, noFollow)
	}
	h, err := winfile.OpenAt(windows.Handle(fd), name, windows.FILE_READ_ATTRIBUTES, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return statHandle(int(h), stat)
}

func closeHandle(fd int) error { return windows.CloseHandle(windows.Handle(fd)) }

func duplicateHandle(fd uintptr) (int, error) {
	self := windows.CurrentProcess()
	var copy windows.Handle
	err := windows.DuplicateHandle(self, windows.Handle(fd), self, &copy, 0, false, windows.DUPLICATE_SAME_ACCESS)
	return int(copy), err
}

func openRegularAt(fd int, name string, _ int) (*os.File, error) {
	h, err := winfile.OpenAt(windows.Handle(fd), name, windows.FILE_GENERIC_READ, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}

// Windows checkouts use a regular HEAD. Reparse points are always refused,
// including in the Git directory, where a junction could leave the checkout.
func readFolderLink(ctx context.Context, roots []string, path string) (string, *folderStat, error) {
	file, err := openFolderFile(ctx, roots, path)
	if err != nil {
		return "", nil, err
	}
	_ = file.Close()
	return "", nil, errFolderNotLink
}

func folderWithin(parent, path string) bool {
	if parent == "" {
		return false
	}
	parent, path = filepath.Clean(parent), filepath.Clean(path)
	for {
		if strings.EqualFold(parent, path) {
			return true
		}
		next := filepath.Dir(path)
		if next == path {
			return false
		}
		path = next
	}
}

func relativeGitPath(parent, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return path
	}
	// Keep parent components intact for the contained-file validator.
	return strings.TrimSuffix(parent, "\\") + "\\" + path
}

func handlePath(h windows.Handle) (string, error) {
	var name [maxResolvedFolderBytes + 8]uint16
	n, err := windows.GetFinalPathNameByHandle(h, &name[0], uint32(len(name)), 0)
	if err != nil {
		return "", err
	}
	if n >= uint32(len(name)) {
		return "", syscall.ENAMETOOLONG
	}
	path, ok := strings.CutPrefix(windows.UTF16ToString(name[:n]), "\\\\?\\")
	if !ok || !localDrive(path) {
		return "", syscall.EINVAL
	}
	return path, nil
}

// Refuse device namespaces, network shares, mapped drives, and alternate streams.
func localDrive(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || path[1] != ':' ||
		strings.Contains(path[2:], ":") || strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", path[0]) < 0 {
		return false
	}
	drive, err := windows.UTF16PtrFromString(path[:2] + "\\")
	return err == nil && windows.GetDriveType(drive) == windows.DRIVE_FIXED
}

func usableTypedPath(path string) bool {
	path = filepath.FromSlash(path)
	if !localDrive(path) {
		return false
	}
	for part := range strings.SplitSeq(path[3:], "\\") {
		if part != "" && !winfile.ValidName(part) {
			return false
		}
	}
	return true
}

func openAnchoredDirectory(ctx context.Context, path string) (int, error) {
	if !localDrive(path) || filepath.Clean(path) != path {
		return -1, syscall.EINVAL
	}
	drive, err := windows.UTF16PtrFromString(path[:3])
	if err != nil {
		return -1, err
	}
	h, err := windows.CreateFile(drive, windows.FILE_GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return -1, err
	}
	fd := int(h)
	for part := range strings.SplitSeq(path[3:], "\\") {
		if part == "" {
			continue
		}
		child, err := openContainedDirectory(ctx, fd, part)
		_ = closeHandle(fd)
		if err != nil {
			return -1, err
		}
		fd = child
	}
	return fd, nil
}

func openContainedDirectory(ctx context.Context, fd int, name string) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	dir, err := winfile.OpenAt(windows.Handle(fd), name, windows.FILE_GENERIC_READ, windows.FILE_DIRECTORY_FILE)
	if errors.Is(err, windows.ERROR_DIRECTORY) {
		return -1, syscall.ENOTDIR
	}
	return int(dir), err
}

func openFolderDirectoryAt(ctx context.Context, base *os.File, canonical, path string) (*os.File, string, error) {
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	path = filepath.FromSlash(path)
	var fd int
	var err error
	if filepath.IsAbs(path) {
		fd, err = openAnchoredDirectory(ctx, filepath.Clean(path))
	} else {
		if base == nil || filepath.VolumeName(path) != "" || strings.HasPrefix(path, "\\") || !reservedPathMatches(ctx, base, canonical) {
			return nil, "", syscall.EINVAL
		}
		fd, err = duplicateHandle(base.Fd())
		for part := range strings.SplitSeq(path, "\\") {
			if err != nil {
				break
			}
			if part == "" || part == "." {
				continue
			}
			parent := fd
			if part == ".." {
				canonical = filepath.Dir(canonical)
				fd, err = openAnchoredDirectory(ctx, canonical)
			} else {
				canonical = filepath.Join(canonical, part)
				fd, err = openContainedDirectory(ctx, parent, part)
			}
			_ = closeHandle(parent)
		}
	}
	if err != nil {
		return nil, "", err
	}
	resolved, err := handlePath(windows.Handle(fd))
	if err != nil {
		_ = closeHandle(fd)
		return nil, "", err
	}
	return os.NewFile(uintptr(fd), resolved), resolved, nil
}

func parentDirectory(ctx context.Context, dir *os.File, root string) (int, error) {
	if !reservedPathMatches(ctx, dir, root) {
		return -1, errFolderUnreadable
	}
	return openAnchoredDirectory(ctx, filepath.Dir(root))
}

func accessDirectory(dir *os.File, write bool) error {
	if !write {
		_, err := directoryIdentity(dir)
		return err
	}
	path, err := handlePath(windows.Handle(dir.Fd()))
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// FILE_APPEND_DATA is FILE_ADD_SUBDIRECTORY on a directory.
	h, err := windows.CreateFile(name, windows.FILE_APPEND_DATA|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	writable := os.NewFile(uintptr(h), path)
	defer writable.Close()
	a, errA := directoryIdentity(dir)
	b, errB := directoryIdentity(writable)
	if errA != nil || errB != nil || a != b {
		return errFolderUnreadable
	}
	return nil
}

func privateSnapshot(base string) (string, error) {
	fd, err := openAnchoredDirectory(context.Background(), filepath.Clean(base))
	if err != nil {
		return "", err
	}
	defer closeHandle(fd)
	name := "lgtm-checkout-" + rand.Text()
	stage, err := newStage(fd, name)
	if err != nil {
		return "", err
	}
	defer stage.Close()
	if !repositoryEntryMatches(fd, name, stage) {
		_ = discardHandle(stage)
		return "", errFolderUnreadable
	}
	return filepath.Join(base, name), nil
}

func installedFolderGit(checkout checkoutPaths) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !localDrive(dir) {
			continue
		}
		path := filepath.Join(dir, "git.exe")
		if !platform.TrustedPath(path) {
			continue
		}
		file, err := platform.Open(path, os.O_RDONLY, 0)
		if err != nil {
			continue
		}
		resolved, err := handlePath(windows.Handle(file.Fd()))
		_ = file.Close()
		if err == nil && !folderWithin(checkout.root, resolved) && !folderWithin(checkout.gitDir, resolved) &&
			!folderWithin(checkout.commonDir, resolved) && platform.TrustedPath(resolved) {
			return resolved
		}
	}
	return ""
}

func gitRoot(git string) string         { return filepath.VolumeName(git) + "\\" }
func environmentKey(name string) string { return strings.ToUpper(name) }

func runGitCommand(cmd *exec.Cmd, _ bool) error {
	cmd.WaitDelay = time.Second
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = new(syscall.SysProcAttr)
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	job, err := winjob.Start(cmd)
	if err != nil {
		return err
	}
	defer job.Close()
	return cmd.Wait()
}

// FindGit selects a native executable outside any working directory search.
func FindGit() string { return installedFolderGit(checkoutPaths{}) }
