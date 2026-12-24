//go:build unix

package folders

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func makeRepositoryStage(ctx context.Context, rootFD, nameLimit int, beforeOpen func(int, string) error) (*os.File, string, error) {
	for _, marker := range "~@+=,%" {
		if ctx.Err() != nil {
			break
		}
		token := string(marker) + rand.Text()
		name := ".lgtm-init" + token
		if len(name) > nameLimit {
			name = token[:min(len(token), nameLimit)]
		}
		err := unix.Mkdirat(rootFD, name, 0o700)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			break
		}
		stage := openRepositoryStage(rootFD, name, beforeOpen)
		if stage == nil {
			break
		}
		return stage, name, nil
	}
	return nil, "", errFolderUnreadable
}

func openRepositoryStage(parent int, name string, beforeOpen func(int, string) error) (stage *os.File) {
	var created unix.Stat_t
	if unix.Fstatat(parent, name, &created, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		created.Mode&unix.S_IFMT != unix.S_IFDIR || created.Uid != uint32(os.Geteuid()) || created.Mode&0o077 != 0 {
		return nil
	}
	defer func() {
		// Until initialization begins, remove only the empty entry whose identity was recorded at creation.
		if stage == nil && repositoryEntryMatchesStat(parent, name, &created) {
			_ = unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
		}
	}()
	if beforeOpen != nil && beforeOpen(parent, name) != nil {
		return nil
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || opened.Dev != created.Dev || opened.Ino != created.Ino ||
		opened.Uid != uint32(os.Geteuid()) || opened.Mode&0o077 != 0 {
		_ = unix.Close(fd)
		return nil
	}
	return os.NewFile(uintptr(fd), name)
}

func repositoryEntryMatches(parent int, name string, held *os.File) bool {
	var opened unix.Stat_t
	return unix.Fstat(int(held.Fd()), &opened) == nil && repositoryEntryMatchesStat(parent, name, &opened)
}

func repositoryEntryMatchesStat(parent int, name string, expected *unix.Stat_t) bool {
	var named unix.Stat_t
	return unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		named.Mode&unix.S_IFMT == unix.S_IFDIR && expected.Dev == named.Dev && expected.Ino == named.Ino
}

func retireRepositoryStage(parent int, name string, held *os.File) bool {
	// Open a separate directory stream so a caller's reads cannot skip entries during cleanup.
	fd, err := unix.Openat(int(held.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	if !emptyRepositoryStage(dir) {
		return false
	}
	if !repositoryEntryMatches(parent, name, held) {
		// The held contents are gone. A substitute at the original name belongs to someone else.
		return true
	}
	err = unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
	return err == nil || errors.Is(err, unix.ENOENT)
}

func emptyRepositoryStage(dir *os.File) bool {
	fd := int(dir.Fd())
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return false
	}
	for _, name := range names {
		var entry unix.Stat_t
		if err := unix.Fstatat(fd, name, &entry, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return false
		}
		if entry.Mode&unix.S_IFMT == unix.S_IFDIR {
			childFD, err := openContainedDirectory(context.Background(), fd, name)
			if err != nil {
				return false
			}
			child := os.NewFile(uintptr(childFD), name)
			var opened unix.Stat_t
			ok := unix.Fstat(childFD, &opened) == nil && opened.Dev == entry.Dev && opened.Ino == entry.Ino &&
				emptyRepositoryStage(child) && repositoryEntryMatches(fd, name, child) &&
				unix.Unlinkat(fd, name, unix.AT_REMOVEDIR) == nil
			_ = child.Close()
			if !ok {
				return false
			}
		} else if unix.Unlinkat(fd, name, 0) != nil {
			return false
		}
	}
	return true
}

const repositoryInitDescriptor = 3

// InitRepositoryMain initializes Git in the inherited directory of the private folder-init process.
func InitRepositoryMain() int {
	if unix.Fchdir(repositoryInitDescriptor) != nil {
		return 1
	}
	// Only this helper changes its working directory. Its working directory still pins the inode.
	_ = unix.Close(repositoryInitDescriptor)
	root, _ := os.Getwd()
	// Trusted Git must be installed outside the staging directory. If the directory
	// has no usable absolute name, rely on the install path's ownership checks.
	excluded := root
	if excluded == "" {
		excluded = "."
	}
	git := installedFolderGit(checkoutPaths{root: excluded, gitDir: excluded, commonDir: excluded})
	if git == "" {
		return 1
	}
	if root != "" && len(root)+len("/.git/refs/heads/main.lock") < unix.PathMax {
		if unix.Mkdir(".git", 0o700) == nil && runRepositoryGitInit(git, ".") {
			return 0
		}
	} else if initLongRepository(git, os.Getenv(repositoryInitScratchVariable)) == nil {
		return 0
	}
	return 1
}

// repositoryInitScratchVariable names the environment variable through which RunRepositoryInit
// gives the helper its scratch folder for a long path.
const repositoryInitScratchVariable = "LGTM_FOLDER_INIT_SCRATCH"

// initLongRepository makes the repository's metadata in scratch, the empty private folder that
// the caller of the helper made and removes, and installs it in the staging directory.
func initLongRepository(git, scratch string) error {
	// Git canonicalizes its worktree and metadata paths. Generate the empty metadata in
	// a short private directory, then install it through the pinned staging directory.
	if !filepath.IsAbs(scratch) || filepath.Clean(scratch) != scratch {
		return errFolderUnreadable
	}
	if info, err := os.Lstat(scratch); err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return errFolderUnreadable
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		return errFolderUnreadable
	}
	stage, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer stage.Close()
	if !runRepositoryGitInit(git, scratch) {
		return errFolderUnreadable
	}
	if err := stage.Mkdir(".git", 0o700); err != nil {
		return err
	}
	metadata := os.DirFS(filepath.Join(scratch, ".git"))
	return fs.WalkDir(metadata, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		dst := filepath.Join(".git", path)
		if entry.IsDir() {
			return stage.Mkdir(dst, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return errFolderUnreadable
		}
		content, err := fs.ReadFile(metadata, path)
		if err != nil {
			return err
		}
		file, err := stage.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, err = file.Write(content)
		return errors.Join(err, file.Close())
	})
}

// RunRepositoryInit passes a held directory to the absolute runner helper executable.
//
// It also makes the helper's scratch folder for a long path and removes it after the helper
// has exited or was stopped, so that a stopped helper leaves no folder behind.
func RunRepositoryInit(ctx context.Context, helper string, dir *os.File) error {
	if !filepath.IsAbs(helper) || dir == nil {
		return errFolderUnreadable
	}
	scratch, err := os.MkdirTemp("", "lgtm-git-init-")
	if err != nil {
		return errFolderUnreadable
	}
	defer os.RemoveAll(scratch)
	if scratch, err = filepath.Abs(scratch); err != nil {
		return errFolderUnreadable
	}
	cmd := exec.CommandContext(ctx, helper, "folder-init")
	cmd.ExtraFiles = []*os.File{dir}
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), repositoryInitScratchVariable + "=" + scratch}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) != nil {
			return os.ErrProcessDone
		}
		return nil
	}
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil || ctx.Err() != nil {
		return errFolderUnreadable
	}
	return nil
}

func publishStage(fd int, stagingName, name string, stage *os.File) error {
	return publishRepository(fd, stagingName, name)
}

func createSeedFile(parent *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func copySeedMetadata(ctx context.Context, source string, parent *os.File, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(source, name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := unix.Mkdirat(int(parent.Fd()), name, 0700); err != nil {
			return err
		}
		child, err := seedDirectory(ctx, parent, name)
		if err != nil {
			return err
		}
		defer child.Close()
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copySeedMetadata(ctx, path, child, e.Name()); err != nil {
				return err
			}
		}
		return child.Sync()
	}
	if !info.Mode().IsRegular() {
		return errFolderUnreadable
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return writeSeedFile(parent, name, string(data))
}

func openCloneStage(parent int, name string) (*os.File, error) {
	fd, err := openContainedDirectory(context.Background(), parent, name)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func makeSeedDirectory(parent *os.File, name string) error {
	return unix.Mkdirat(int(parent.Fd()), name, 0755)
}
