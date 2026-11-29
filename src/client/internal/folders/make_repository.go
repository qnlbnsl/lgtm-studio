package folders

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// RepositoryOptions supplies screening, initialization, the final clock check and optional checkpoints.
type RepositoryOptions struct {
	SafeKey           func(string) bool
	InitGit           func(context.Context, *os.File) error
	CanPublish        func() bool
	BeforeRootRecheck func(context.Context) error
	AfterPublish      func(context.Context) error

	// BeforeStageOpen is the test writer's stub for injecting a failure after staging creation and before open.
	BeforeStageOpen func(parent int, name string) error
	// SyncDirectory is the test writer's stub for observing or failing a directory flush.
	SyncDirectory func(*os.File) error
}

// ErrRepositoryExpired means the final clock check declined before publication.
var ErrRepositoryExpired = errors.New("repository creation expired")

var errRepositoryUnknown = errors.New("The outcome of the folder request is unknown.")

const (
	noRepositoryRefusal   = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_UNSPECIFIED
	repositoryPathRefusal = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE
	repositoryReadRefusal = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NOT_READABLE
	repositoryNameRefusal = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS
	repositoryInitRefusal = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_INITIALIZATION_FAILED
)

// MakeRepository creates an unborn repository and reports it after verifying publication.
func MakeRepository(ctx context.Context, configured string, command *linkv1.MakeRepository, opts RepositoryOptions) (
	facts *linkv1.FolderFacts, refusal linkv1.RepositoryRefusal, err error,
) {
	name := command.GetName()
	if !validRepositoryName(name) || opts.SafeKey == nil || !opts.SafeKey(name) {
		return nil, repositoryPathRefusal, nil
	}
	root, canonical, err := OpenRepositoryRoot(ctx, configured)
	if err != nil {
		if errors.Is(err, errFolderUnreadable) {
			return nil, repositoryReadRefusal, nil
		}
		return nil, repositoryPathRefusal, nil
	}
	defer root.Close()

	path := filepath.Join(canonical, name)
	if canonical != command.GetExpectedRoot() || len(path) > maxResolvedFolderBytes || !opts.SafeKey(path) {
		return nil, repositoryPathRefusal, nil
	}
	rootFD := int(root.Fd())
	var entry unix.Stat_t
	switch err := unix.Fstatat(rootFD, name, &entry, unix.AT_SYMLINK_NOFOLLOW); {
	case err == nil:
		return nil, repositoryNameRefusal, nil
	case !errors.Is(err, unix.ENOENT):
		return nil, repositoryReadRefusal, nil
	}
	if opts.InitGit == nil {
		return nil, repositoryInitRefusal, nil
	}
	// Leave room for staging even when the requested name uses the last byte of the path budget.
	stageNameLimit := maxResolvedFolderBytes - len(path) + len(name)
	stage, stagingName, err := makeRepositoryStage(ctx, rootFD, stageNameLimit)
	if err != nil {
		return nil, repositoryInitRefusal, nil
	}
	defer stage.Close()
	retire := true
	defer func() {
		if retire && !retireRepositoryStage(rootFD, stagingName, stage) {
			refusal, err = noRepositoryRefusal, errRepositoryUnknown
		}
	}()

	if opts.InitGit(ctx, stage) != nil {
		return nil, repositoryInitRefusal, nil
	}
	if opts.BeforeRootRecheck != nil && opts.BeforeRootRecheck(ctx) != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}
	if !repositoryRootMatches(ctx, configured, canonical, root) || !repositoryEntryMatches(rootFD, stagingName, stage) {
		return nil, repositoryPathRefusal, nil
	}
	if opts.CanPublish == nil || !opts.CanPublish() {
		return nil, noRepositoryRefusal, ErrRepositoryExpired
	}
	if ctx.Err() != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}

	if err := publishRepository(rootFD, stagingName, name); err != nil {
		// A missing or substituted source leaves publication uncertain. Keep the held directory.
		if !repositoryEntryMatches(rootFD, stagingName, stage) {
			retire = false
			return nil, noRepositoryRefusal, errRepositoryUnknown
		}
		if errors.Is(err, unix.EEXIST) || errors.Is(err, unix.ENOTEMPTY) {
			return nil, repositoryNameRefusal, nil
		}
		return nil, repositoryInitRefusal, nil
	}
	retire = false

	if opts.AfterPublish != nil && opts.AfterPublish(ctx) != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}
	if stage.Sync() != nil || root.Sync() != nil ||
		!repositoryRootMatches(ctx, configured, canonical, root) || !repositoryEntryMatches(rootFD, name, stage) {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}

	branch := "main"
	return &linkv1.FolderFacts{
		ResolvedPath:     path,
		Name:             name,
		MainBranch:       branch,
		CheckedOutBranch: &branch,
		Clean:            true,
	}, noRepositoryRefusal, nil
}

func validRepositoryName(name string) bool {
	if len(name) < 1 || len(name) > 128 || name == "." || name == ".." {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func repositoryRootMatches(ctx context.Context, configured, canonical string, held *os.File) bool {
	named, resolved, err := OpenRepositoryRoot(ctx, configured)
	if err != nil {
		return false
	}
	defer named.Close()
	heldInfo, heldErr := held.Stat()
	namedInfo, namedErr := named.Stat()
	return resolved == canonical && heldErr == nil && namedErr == nil && os.SameFile(heldInfo, namedInfo)
}

func makeRepositoryStage(ctx context.Context, rootFD, nameLimit int) (*os.File, string, error) {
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
		fd, err := unix.Openat(rootFD, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			break
		}
		var info unix.Stat_t
		if unix.Fstat(fd, &info) != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&0o077 != 0 {
			_ = unix.Close(fd)
			break
		}
		return os.NewFile(uintptr(fd), name), name, nil
	}
	return nil, "", errFolderUnreadable
}

func repositoryEntryMatches(parent int, name string, held *os.File) bool {
	var opened, named unix.Stat_t
	return unix.Fstat(int(held.Fd()), &opened) == nil &&
		unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		named.Mode&unix.S_IFMT == unix.S_IFDIR && opened.Dev == named.Dev && opened.Ino == named.Ino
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
	// The working directory pins the inode. Git does not need the descriptor itself.
	_ = unix.Close(repositoryInitDescriptor)
	root, err := os.Getwd()
	if err != nil {
		return 1
	}
	gitDir := filepath.Join(root, ".git")
	git := installedFolderGit(checkoutPaths{root: root, gitDir: gitDir, commonDir: gitDir})
	if git == "" {
		return 1
	}
	if unix.Mkdir(".git", 0o700) != nil {
		return 1
	}

	// Apply the same isolation as runFolderGit, with the held worktree as the current directory.
	cmd := exec.Command(git, "--no-optional-locks", "--git-dir=.git", "--work-tree=.",
		"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath="+os.DevNull,
		"-c", "core.untrackedCache=false", "-c", "core.commitGraph=false",
		"init", "--quiet", "--template=", "--initial-branch=main")
	cmd.Env = []string{
		"PATH=" + filepath.Dir(git), "HOME=.", "XDG_CONFIG_HOME=.", "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=" + os.DevNull, "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0",
	}
	var diagnostic folderGitDiagnostic
	cmd.Stderr = &diagnostic
	if cmd.Run() != nil || diagnostic.reported {
		return 1
	}
	return 0
}

// RunRepositoryInit passes a held directory to the absolute client helper executable.
func RunRepositoryInit(ctx context.Context, helper string, dir *os.File) error {
	if !filepath.IsAbs(helper) || dir == nil {
		return errFolderUnreadable
	}
	cmd := exec.CommandContext(ctx, helper, "folder-init")
	cmd.ExtraFiles = []*os.File{dir}
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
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
