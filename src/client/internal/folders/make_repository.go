package folders

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	// PrepareTimeout, when positive, bounds the work before publication: staging, Git
	// initialization, the root recheck and the final clock check. Publication ends that bound.
	// The checkpoint after publication and the verification run under the caller's context alone.
	PrepareTimeout time.Duration

	// BeforeStageOpen runs after the new staging entry is identified and before it is opened.
	BeforeStageOpen func(parent int, name string) error
	// SyncDirectory overrides the directory flush when supplied.
	SyncDirectory func(*os.File) error
}

// ErrRepositoryExpired means the creation expired before publication: the final clock check
// declined, or the preparation bound ended staging, Git initialization or the root recheck.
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
// The caller's context ends the whole creation. The optional preparation bound ends only the
// work before publication, so a creation that published is still verified and reported.
func MakeRepository(ctx context.Context, configured string, command *linkv1.MakeRepository, opts RepositoryOptions) (
	facts *linkv1.FolderFacts, refusal linkv1.RepositoryRefusal, err error,
) {
	published := ctx
	if opts.PrepareTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.PrepareTimeout)
		defer cancel()
	}
	prepare := ctx
	// unpublished settles a step before publication. When the preparation bound ended the step
	// while the caller's context still holds, the creation expired before publication.
	unpublished := func(refusal linkv1.RepositoryRefusal, err error) (*linkv1.FolderFacts, linkv1.RepositoryRefusal, error) {
		if prepare.Err() != nil && published.Err() == nil {
			return nil, noRepositoryRefusal, ErrRepositoryExpired
		}
		return nil, refusal, err
	}
	name := command.GetName()
	if !validRepositoryName(name) || opts.SafeKey == nil || !opts.SafeKey(name) {
		return nil, repositoryPathRefusal, nil
	}
	configured, expected := repositoryRootFor(configured, command.GetExpectedRoot(), command.GetUseWorkspace())
	root, canonical, err := OpenRepositoryRoot(ctx, configured)
	if err != nil {
		if errors.Is(err, errFolderUnreadable) {
			return nil, repositoryReadRefusal, nil
		}
		return nil, repositoryPathRefusal, nil
	}
	defer root.Close()

	path := filepath.Join(canonical, name)
	if canonical != expected || len(path) > maxResolvedFolderBytes || !opts.SafeKey(path) {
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
	stage, stagingName, err := makeRepositoryStage(ctx, rootFD, stageNameLimit, opts.BeforeStageOpen)
	if err != nil {
		return unpublished(repositoryInitRefusal, nil)
	}
	defer stage.Close()
	retire := true
	defer func() {
		if retire && !retireRepositoryStage(rootFD, stagingName, stage) {
			refusal, err = noRepositoryRefusal, errRepositoryUnknown
		}
	}()

	if opts.InitGit(ctx, stage) != nil {
		return unpublished(repositoryInitRefusal, nil)
	}
	// The new repository is attached by its report, so it carries its attachment mark from the
	// start (issue 1718). A mark that cannot be written fails the creation while the repository is
	// still staged, so no folder is left at a path that was reported as failed.
	written, err := stagedAttachmentMark(ctx, stage)
	if err != nil || written == "" {
		return unpublished(repositoryInitRefusal, nil)
	}
	mark := &written
	if opts.BeforeRootRecheck != nil && opts.BeforeRootRecheck(ctx) != nil {
		return unpublished(noRepositoryRefusal, errRepositoryUnknown)
	}
	matches, rootErr := repositoryRootMatches(ctx, configured, canonical, root)
	if ctx.Err() != nil {
		return unpublished(noRepositoryRefusal, errRepositoryUnknown)
	}
	if rootErr != nil {
		return nil, repositoryReadRefusal, nil
	}
	if !matches || !repositoryEntryMatches(rootFD, stagingName, stage) {
		return nil, repositoryPathRefusal, nil
	}
	canPublish := opts.CanPublish != nil && opts.CanPublish()
	if ctx.Err() != nil {
		return unpublished(noRepositoryRefusal, errRepositoryUnknown)
	}
	if !canPublish {
		return nil, noRepositoryRefusal, ErrRepositoryExpired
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
	// The bound of preparation no longer applies. Only the caller's context ends verification.
	ctx = published

	if opts.AfterPublish != nil && opts.AfterPublish(ctx) != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}
	syncDirectory := opts.SyncDirectory
	if syncDirectory == nil {
		syncDirectory = (*os.File).Sync
	}
	if syncDirectory(stage) != nil || syncDirectory(root) != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}
	matches, rootErr = repositoryRootMatches(ctx, configured, canonical, root)
	if rootErr != nil || !matches || !repositoryEntryMatches(rootFD, name, stage) || ctx.Err() != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}

	branch := "main"
	return &linkv1.FolderFacts{
		ResolvedPath:     path,
		Name:             name,
		MainBranch:       branch,
		CheckedOutBranch: &branch,
		Clean:            true,
		AttachmentMark:   mark,
	}, noRepositoryRefusal, nil
}

// stagedAttachmentMark writes the attachment mark into the Git folder of the staged repository.
func stagedAttachmentMark(ctx context.Context, stage *os.File) (string, error) {
	return stagedAttachmentMarkAt(ctx, int(stage.Fd()))
}

// stagedAttachmentMarkAt writes the attachment mark into the .git folder of the open, staged
// repository folder stageFD.
func stagedAttachmentMarkAt(ctx context.Context, stageFD int) (string, error) {
	gitFD, err := openContainedDirectory(ctx, stageFD, ".git")
	if err != nil {
		return "", err
	}
	defer unix.Close(gitFD)
	return ensureAttachmentMarkAt(ctx, gitFD)
}

// reservedRepositoryFolders are the folders that the client keeps in its repositories folder: the
// temporary worktrees of merges and the worktrees of agents, which the runner makes in its folder
// "worktrees". A new repository or a clone never takes one of these names, in any case, because a
// macOS file system ignores case by default.
var reservedRepositoryFolders = []string{mergesFolder, "worktrees"}

func validRepositoryName(name string) bool {
	if len(name) < 1 || len(name) > 128 || name == "." || name == ".." {
		return false
	}
	for _, reserved := range reservedRepositoryFolders {
		if strings.EqualFold(name, reserved) {
			return false
		}
	}
	for i := range len(name) {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func repositoryRootMatches(ctx context.Context, configured, canonical string, held *os.File) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	named, resolved, err := OpenRepositoryRoot(ctx, configured)
	if errors.Is(err, errFolderUnusable) {
		return false, nil
	}
	if err != nil {
		return false, errFolderUnreadable
	}
	defer named.Close()
	if resolved != canonical {
		return false, nil
	}
	heldInfo, heldErr := held.Stat()
	namedInfo, namedErr := named.Stat()
	if heldErr != nil || namedErr != nil {
		return false, errFolderUnreadable
	}
	return os.SameFile(heldInfo, namedInfo), nil
}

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

func runRepositoryGitInit(git, workTree string) bool {
	args := []string{"--no-optional-locks", "--git-dir=" + filepath.Join(workTree, ".git"), "--work-tree=" + workTree,
		"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.untrackedCache=false", "-c", "core.commitGraph=false",
		"init", "--quiet", "--template=", "--initial-branch=main"}
	if workTree != "." {
		// The explicit directory lets Git enter the short worktree before resolving its paths.
		args = append(args, workTree)
	}
	cmd := exec.Command(git, args...)
	cmd.Env = []string{
		"PATH=" + filepath.Dir(git), "HOME=" + workTree, "XDG_CONFIG_HOME=" + workTree, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=" + os.DevNull, "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0",
	}
	var diagnostic folderGitDiagnostic
	cmd.Stderr = &diagnostic
	return cmd.Run() == nil && !diagnostic.reported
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

// RunRepositoryInit passes a held directory to the absolute client helper executable.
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
