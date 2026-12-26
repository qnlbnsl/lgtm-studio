package folders

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winfile"
	"golang.org/x/sys/windows"
)

func validStageName(name string) bool { return winfile.ValidName(name) }

func newStage(parent int, name string) (*os.File, error) {
	sd, err := platform.PrivateDescriptor()
	if err != nil {
		return nil, err
	}
	// A handle with DELETE access lets us publish or retire exactly what we
	// created. Other opens cannot move or replace it during initialization.
	h, err := winfile.CreateAt(windows.Handle(parent), name, windows.FILE_GENERIC_READ|windows.DELETE, windows.FILE_DIRECTORY_FILE, sd)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), name)
	if info, err := f.Stat(); err != nil || !platform.Private(f, info) {
		_ = discardHandle(f)
		_ = f.Close()
		return nil, errFolderUnreadable
	}
	return f, nil
}

func makeRepositoryStage(ctx context.Context, parent, limit int, before func(int, string) error) (*os.File, string, error) {
	for _, marker := range "~@+=,%" {
		if ctx.Err() != nil {
			break
		}
		token := string(marker) + rand.Text()
		name := ".lgtm-init" + token
		if len(name) > limit {
			name = token[:min(len(token), limit)]
		}
		stage, err := newStage(parent, name)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if before != nil && before(parent, name) != nil {
			_ = discardHandle(stage)
			_ = stage.Close()
			break
		}
		return stage, name, nil
	}
	return nil, "", errFolderUnreadable
}

func repositoryEntryMatches(parent int, name string, held *os.File) bool {
	var opened, named folderStat
	return statHandle(int(held.Fd()), &opened) == nil && statAt(parent, name, &named, noFollow) == nil &&
		named.Mode == directoryMode && opened.Dev == named.Dev && opened.Ino == named.Ino
}

func publishStage(parent int, stagingName, name string, held *os.File) error {
	if !repositoryEntryMatches(parent, stagingName, held) {
		return errFolderUnreadable
	}
	return winfile.RenameAt(windows.Handle(held.Fd()), windows.Handle(parent), name)
}

// Windows cannot FlushFileBuffers on an ordinary read-only directory handle.
// Each metadata file and clone note is flushed before closing. Recheck the
// directory handle here and verify the published name in the caller.
func syncRepositoryDirectory(dir *os.File) error {
	_, err := directoryIdentity(dir)
	return err
}

func createCloneStage(parent int, name string) error {
	stage, err := newStage(parent, name)
	if err != nil {
		return err
	}
	return stage.Close()
}

func openCloneStage(parent int, name string) (*os.File, error) {
	h, err := winfile.OpenAt(windows.Handle(parent), name, windows.FILE_GENERIC_READ|windows.DELETE, windows.FILE_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), name)
	if info, err := f.Stat(); err != nil || !platform.Private(f, info) {
		_ = f.Close()
		return nil, errFolderUnreadable
	}
	return f, nil
}

func publishRepository(parent int, stagingName, name string) error {
	stage, err := openCloneStage(parent, stagingName)
	if err != nil {
		return err
	}
	defer stage.Close()
	return publishStage(parent, stagingName, name, stage)
}

func restoreCloneStage(fd int, name, stage string) error {
	return publishRepository(fd, name, stage)
}

func removeCloneStage(path string) bool {
	if !cloneStagePath(path) {
		return false
	}
	fd, err := openAnchoredDirectory(context.Background(), filepath.Dir(path))
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	defer closeHandle(fd)
	name := filepath.Base(path)
	stage, err := openCloneStage(fd, name)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	defer stage.Close()
	return retireRepositoryStage(fd, name, stage)
}

func retireRepositoryStage(parent int, name string, held *os.File) bool {
	return repositoryEntryMatches(parent, name, held) && discardTree(held) == nil
}

// Never recurse by path or through a reparse point. A failed cleanup keeps
// the clone note for recovery and never falls back to deleting by path.
func discardTree(dir *os.File) error {
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		h, err := winfile.OpenAt(windows.Handle(dir.Fd()), name, windows.FILE_GENERIC_READ|windows.DELETE, 0)
		if err != nil {
			return err
		}
		child := os.NewFile(uintptr(h), name)
		info, err := child.Stat()
		if err == nil {
			if info.IsDir() {
				err = discardTree(child)
			} else {
				err = discardHandle(child)
			}
		}
		if err := errors.Join(err, child.Close()); err != nil {
			return err
		}
	}
	return discardHandle(dir)
}

func discardHandle(file *os.File) error {
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE)
	return windows.SetFileInformationByHandle(windows.Handle(file.Fd()), windows.FileDispositionInfoEx,
		(*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)))
}

const repositoryInitScratchVariable = "LGTM_FOLDER_INIT_SCRATCH"

// InitRepositoryMain initializes a short private worktree. Git sees no
// checkout-controlled paths. The parent installs its files by handle.
func InitRepositoryMain() int {
	root, err := os.Getwd()
	if err != nil || !strings.EqualFold(root, os.Getenv(repositoryInitScratchVariable)) {
		return 1
	}
	if info, err := os.Stat("."); err != nil || !platform.PrivatePath(root, info) {
		return 1
	}
	git := installedFolderGit(checkoutPaths{root: root})
	if git == "" || os.Mkdir(".git", 0o700) != nil || !runRepositoryGitInit(git, ".") {
		return 1
	}
	return 0
}

// RunRepositoryInit keeps the staging directory locked against replacement.
// Windows has no inherited working-directory descriptor. Instead of handing
// Git a mutable destination path, copy its fresh metadata into the handle.
func RunRepositoryInit(ctx context.Context, helper string, dir *os.File) error {
	if dir == nil || !filepath.IsAbs(helper) {
		return errFolderUnreadable
	}
	scratch, err := privateSnapshot(os.TempDir())
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	cmd := exec.CommandContext(ctx, helper, "folder-init")
	cmd.Dir = scratch
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), repositoryInitScratchVariable + "=" + scratch}
	if runGitCommand(cmd, false) != nil || ctx.Err() != nil {
		return errFolderUnreadable
	}
	src, err := openAnchoredDirectory(ctx, scratch)
	if err != nil {
		return err
	}
	defer closeHandle(src)
	return installMetadata(ctx, windows.Handle(src), windows.Handle(dir.Fd()), ".git")
}

func installMetadata(ctx context.Context, source, parent windows.Handle, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h, err := winfile.OpenAt(source, name, windows.FILE_GENERIC_READ, 0)
	if err != nil {
		return err
	}
	src := os.NewFile(uintptr(h), name)
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		dest, err := winfile.CreateAt(parent, name, windows.FILE_GENERIC_READ, windows.FILE_DIRECTORY_FILE, nil)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(dest)
		names, err := src.Readdirnames(-1)
		if err != nil {
			return err
		}
		for _, child := range names {
			if err := installMetadata(ctx, h, dest, child); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return errFolderUnreadable
	}
	dest, err := winfile.CreateAt(parent, name, windows.FILE_GENERIC_WRITE, windows.FILE_NON_DIRECTORY_FILE, nil)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(dest), name)
	_, err = io.Copy(file, src)
	return errors.Join(err, file.Sync(), file.Close())
}

func createSeedFile(parent *os.File, name string) (*os.File, error) {
	h, err := winfile.CreateAt(windows.Handle(parent.Fd()), name, windows.FILE_GENERIC_WRITE, windows.FILE_NON_DIRECTORY_FILE, nil)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}

func copySeedMetadata(ctx context.Context, source string, parent *os.File, name string) error {
	src, err := openAnchoredDirectory(ctx, source)
	if err != nil {
		return err
	}
	defer closeHandle(src)
	return installMetadata(ctx, windows.Handle(src), windows.Handle(parent.Fd()), name)
}

func makeSeedDirectory(parent *os.File, name string) error {
	h, err := winfile.CreateAt(windows.Handle(parent.Fd()), name, windows.FILE_GENERIC_READ, windows.FILE_DIRECTORY_FILE, nil)
	if err != nil {
		return err
	}
	return windows.CloseHandle(h)
}
