package agents

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// projectsFolder is the folder of the runner's workspace that holds the private folders of projects
// without a repository. A scan for repositories skips it by its leading dot.
const projectsFolder = ".projects"

var (
	errProjectFolderNotOwn  = errors.New("The private folder of the project is a link, is not a folder, or belongs to another account. Studio changed nothing.")
	errProjectFolderDamaged = errors.New("Git cannot read the private folder of the project. Studio changed nothing.")
	errProjectFolderNoMain  = errors.New("The private folder of the project has no main branch. Studio changed nothing.")
	errProjectFolderForeign = errors.New("The main branch in the private folder of the project does not continue the project's first commit. Studio changed nothing.")
	errProjectFolderMissing = errors.New("The private folder of the project is missing on this machine.")
	errProjectFolderNotMade = errors.New("The machine could not make the private folder of the project.")
	errProjectFolderNotRead = errors.New("The machine could not read the private folder of the project.")
)

// projectPath returns the path of the folder that a start names. A path is returned as it is. The
// name of a project's private folder is the path of that folder. With create, a folder that does
// not exist is made. A folder that exists is only read, and one that is not the project's own is
// refused, because it holds the only copy of the project's work.
func projectPath(ctx context.Context, workspace, name string, create bool) (string, error) {
	project, ok := projectfolder.Project(name)
	if !ok {
		return name, nil
	}
	git := worktreeGit()
	if git == "" || !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return "", worktreeFailure(ctx)
	}
	parent := filepath.Join(workspace, projectsFolder)
	if create {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return "", errProjectFolderNotMade
		}
	}
	if err := ownFolder(parent); err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", errProjectFolderNotRead
	}
	path := filepath.Join(parent, project)
	unlock, err := folders.LockWorktreeRepository(ctx, path)
	if err != nil {
		return "", err
	}
	defer unlock()
	err = ownFolder(path)
	if errors.Is(err, errProjectFolderMissing) && create {
		err = makeProjectFolder(ctx, git, path)
	}
	if err != nil {
		return "", err
	}
	return path, checkProjectFolder(ctx, git, path)
}

// ownFolder accepts a folder of the runner's account that is no link. Only a path that certainly
// does not exist is missing.
func ownFolder(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return errProjectFolderMissing
	}
	if err != nil {
		return errProjectFolderNotRead
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !info.IsDir() || !ok || int(stat.Uid) != os.Getuid() {
		return errProjectFolderNotOwn
	}
	return nil
}

// projectGit runs Git on the Git folder of path itself, so that Git never finds a repository above it.
func projectGit(ctx context.Context, git, path string, input io.Reader, args ...string) (string, error) {
	return worktreeGitInput(ctx, git, path, input, append([]string{"--git-dir=" + filepath.Join(path, ".git"), "--work-tree=" + path}, args...)...)
}

const projectMainRef = "refs/heads/" + projectfolder.MainBranch

// checkProjectFolder accepts a private folder whose main branch is the first commit or continues
// it. It writes nothing.
func checkProjectFolder(ctx context.Context, git, path string) error {
	refused := func(reason error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return reason
	}
	if err := ownFolder(filepath.Join(path, ".git")); err != nil {
		if errors.Is(err, errProjectFolderMissing) {
			return errProjectFolderDamaged
		}
		return err
	}
	main, err := projectGit(ctx, git, path, nil, "for-each-ref", "--format=%(refname)", projectMainRef)
	if err != nil {
		return refused(errProjectFolderDamaged)
	}
	if main != projectMainRef {
		return errProjectFolderNoMain
	}
	_, first := projectfolder.FirstCommit()
	_, err = projectGit(ctx, git, path, nil, "merge-base", "--is-ancestor", first, projectMainRef)
	if errors.Is(err, errWorktreeNoResult) {
		return errProjectFolderForeign
	}
	if err != nil {
		// Git also fails here when the history does not hold the first commit at all.
		if _, readErr := projectGit(ctx, git, path, nil, "rev-list", "--max-parents=0", projectMainRef); readErr == nil && ctx.Err() == nil {
			return errProjectFolderForeign
		}
		return refused(errProjectFolderDamaged)
	}
	return nil
}

// makeProjectFolder makes the private folder at path, which does not exist. The folder is made
// beside its place and gets its name when it is complete, so a machine that stops in between
// leaves no half-made folder at path. The next call removes what it left.
func makeProjectFolder(ctx context.Context, git, path string) error {
	failed := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errProjectFolderNotMade
	}
	draft := path + ".new"
	if err := os.RemoveAll(draft); err != nil {
		return failed()
	}
	for _, step := range []func() error{
		func() error { return os.Mkdir(draft, 0o700) },
		func() error {
			_, err := worktreeGitOutput(ctx, git, draft, "init", "--quiet", "--template=", "--object-format=sha1",
				"--initial-branch="+projectfolder.MainBranch, draft)
			return err
		},
		func() error { return firstEmptyCommit(ctx, git, draft, projectMainRef, true) },
	} {
		if err := step(); err != nil {
			return failed()
		}
	}
	// Nothing is replaced: only an empty folder can stand at path without an error.
	if err := os.Rename(draft, path); err != nil {
		return failed()
	}
	return nil
}

// firstEmptyCommit writes the empty tree directly. It never reads an index,
// stages a file or runs a hook. The zero old value protects a concurrent commit.
func firstEmptyCommit(ctx context.Context, git, path, ref string, private bool) error {
	body, want := projectfolder.FirstCommit()
	if !private {
		// Independent user repositories must not acquire a common root.
		body = append(body, []byte(rand.Text()+"\n")...)
	}
	tree, err := projectGit(ctx, git, path, nil, "hash-object", "-w", "-t", "tree", "--stdin")
	if err != nil {
		return err
	}
	body = append([]byte("tree "+tree), body[bytes.IndexByte(body, '\n'):]...)
	commit, err := projectGit(ctx, git, path, bytes.NewReader(body), "hash-object", "-w", "-t", "commit", "--stdin")
	if err != nil || commit == "" || private && commit != want {
		return errProjectFolderNotMade
	}
	_, err = projectGit(ctx, git, path, nil, "update-ref", "--no-deref", ref, commit, strings.Repeat("0", len(commit)))
	return err
}
