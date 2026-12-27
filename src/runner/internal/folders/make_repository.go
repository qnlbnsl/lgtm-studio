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

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// RepositoryOptions supplies screening, initialization, the final clock check and optional checkpoints.
type RepositoryOptions struct {
	StateDir          string
	SafeKey           func(string) bool
	AfterStage        func(context.Context) error
	Credentials       func(context.Context) (*linkv1.GetPushTokenResponse, error)
	Report            *linkv1.RepositoryMade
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

// MakeRepository checks or creates a repository and reports it after verifying publication.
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
	if !validRepositoryName(name) || opts.SafeKey == nil || !opts.SafeKey(name) || !validSeed(command, opts.SafeKey) {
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
	if !allowedCreationParent(ctx, canonical, opts.StateDir) || canonical != expected || len(path) > maxResolvedFolderBytes || !opts.SafeKey(path) {
		return nil, repositoryPathRefusal, nil
	}
	rootFD := int(root.Fd())
	seed := command.Seed
	var snapshot seedSnapshot
	defer func() {
		if snapshot.path != "" {
			_ = os.RemoveAll(snapshot.path)
		}
	}()
	branch := "main"
	result := &linkv1.FolderFacts{ResolvedPath: path, Name: name, MainBranch: branch, CheckedOutBranch: &branch, Clean: true}
	report := func(commit string) (*linkv1.FolderFacts, linkv1.RepositoryRefusal, error) {
		if seed.GetOrigin() != "" {
			result.Remote = &seed.Origin
		}
		result.Clean = len(seed.GetFiles()) == 0 || commit != ""
		if commit != "" {
			result.FirstCommit = &commit
			result.CurrentCommit = &commit
			result.RootCommits = []string{commit}
			if seed.Publish && !seed.Probe && !snapshot.publish(published, seed, opts) {
				if opts.Report == nil {
					return nil, noRepositoryRefusal, errRepositoryUnknown
				}
				opts.Report.PublicationFailed = true
			}
		}
		return result, noRepositoryRefusal, nil
	}
	var note string
	if seed != nil && !seed.Probe && seed.PublicationCommit == "" && opts.StateDir != "" {
		if !validCloneNoteName(command.OperationId) {
			return nil, repositoryPathRefusal, nil
		}
		note = filepath.Join(opts.StateDir, "repository-stages", command.OperationId)
		if err := recoverSeedStage(rootFD, note); err != nil {
			return unpublished(repositoryInitRefusal, nil)
		}
	}
	var entry folderStat
	switch err := statAt(rootFD, name, &entry, noFollow); {
	case err == nil:
		if seed != nil {
			if commit, ok := verifySeed(ctx, root, command); ok {
				if seed.Publish && !seed.Probe && (opts.InitGit == nil || opts.CanPublish == nil || snapshot.prepare(ctx, seed, opts) != nil || commit != snapshot.commit || !opts.CanPublish()) {
					return unpublished(noRepositoryRefusal, errRepositoryUnknown)
				}
				return report(commit)
			}
		}
		return nil, repositoryNameRefusal, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, repositoryReadRefusal, nil
	}
	if seed.GetPublicationCommit() != "" {
		return nil, repositoryPathRefusal, nil
	}
	if seed.GetProbe() {
		if accessDirectory(root, true) != nil {
			return nil, repositoryReadRefusal, nil
		}
		if opts.Report != nil {
			opts.Report.Available = true
		}
		return result, noRepositoryRefusal, nil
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
		} else if note != "" {
			_ = os.Remove(note)
		}
	}()
	if note != "" && rememberSeedStage(note, stagingName, stage) != nil {
		return unpublished(repositoryInitRefusal, nil)
	}

	if opts.AfterStage != nil && opts.AfterStage(ctx) != nil {
		return unpublished(noRepositoryRefusal, errRepositoryUnknown)
	}
	if seedTree(ctx, stage, seed.GetFiles(), false, true) != nil {
		return unpublished(repositoryInitRefusal, nil)
	}
	if seed.GetOrigin() != "" || len(seed.GetFiles()) > 0 {
		if snapshot.prepare(ctx, seed, opts) != nil || copySeedMetadata(ctx, snapshot.path, stage, ".git") != nil {
			return unpublished(repositoryInitRefusal, nil)
		}
	} else if opts.InitGit(ctx, stage) != nil {
		return unpublished(repositoryInitRefusal, nil)
	}
	if seed != nil {
		meta, err := seedDirectory(ctx, stage, ".git")
		if err != nil {
			return unpublished(repositoryInitRefusal, nil)
		}
		note, err := seedNote(ctx, stage, meta, command.OperationId)
		if err == nil {
			err = writeSeedFile(meta, "studio-creation", note+" "+snapshot.commit)
		}
		meta.Close()
		if err != nil {
			return unpublished(repositoryInitRefusal, nil)
		}
	}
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
	if !matches || !allowedCreationParent(ctx, canonical, opts.StateDir) || !repositoryEntryMatches(rootFD, stagingName, stage) {
		return nil, repositoryPathRefusal, nil
	}
	canPublish := opts.CanPublish != nil && opts.CanPublish()
	if ctx.Err() != nil {
		return unpublished(noRepositoryRefusal, errRepositoryUnknown)
	}
	if !canPublish {
		return nil, noRepositoryRefusal, ErrRepositoryExpired
	}

	if err := publishStage(rootFD, stagingName, name, stage); err != nil {
		// A missing or substituted source leaves publication uncertain. Keep the held directory.
		if !repositoryEntryMatches(rootFD, stagingName, stage) {
			retire = false
			return nil, noRepositoryRefusal, errRepositoryUnknown
		}
		if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.ENOTEMPTY) {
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
		syncDirectory = syncRepositoryDirectory
	}
	if syncDirectory(stage) != nil || syncDirectory(root) != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}
	matches, rootErr = repositoryRootMatches(ctx, configured, canonical, root)
	if rootErr != nil || !matches || !repositoryEntryMatches(rootFD, name, stage) || ctx.Err() != nil {
		return nil, noRepositoryRefusal, errRepositoryUnknown
	}

	return report(snapshot.commit)
}

// reservedRepositoryFolders are the folders that the runner keeps in its repositories folder: the
// temporary worktrees of merges and the worktrees of agents, which the agent supervisor makes in its folder
// "worktrees". A new repository or a clone never takes one of these names, in any case, because a
// macOS file system ignores case by default.
var reservedRepositoryFolders = []string{mergesFolder, "worktrees"}

func validRepositoryName(name string) bool {
	if !validStageName(name) || len(name) < 1 || len(name) > 128 || name == "." || name == ".." {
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

func runRepositoryGitInit(git, workTree string) bool {
	args := []string{"--no-optional-locks", "--git-dir=" + filepath.Join(workTree, ".git"), "--work-tree=" + workTree,
		"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + gitNull,
		"-c", "core.untrackedCache=false", "-c", "core.commitGraph=false",
		"init", "--quiet", "--template=", "--initial-branch=main"}
	if workTree != "." {
		// The explicit directory lets Git enter the short worktree before resolving its paths.
		args = append(args, workTree)
	}
	cmd := exec.Command(git, args...)
	cmd.Env = []string{
		"PATH=" + filepath.Dir(git), "HOME=" + workTree, "XDG_CONFIG_HOME=" + workTree, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=" + gitNull, "GIT_CONFIG_GLOBAL=" + gitNull,
		"GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0",
	}
	var diagnostic folderGitDiagnostic
	cmd.Stderr = &diagnostic
	return cmd.Run() == nil && !diagnostic.reported
}
