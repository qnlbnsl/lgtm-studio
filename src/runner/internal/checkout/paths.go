// Package checkout answers the machine calls of Files and Git for one checkout: a main checkout of
// a repository or the worktree of an agent. It is part 9 of stage 2, sprint A, in
// docs/specs/2026-12-02-rest-of-the-website-design.md.
//
// Every path of a call is relative to its checkout, and no call leaves the checkout: the runner
// opens the checkout as an os.Root, and on Linux it checks each path with openat2 and
// RESOLVE_BENEATH before it uses it. `.git` is never listed, read or written.
package checkout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

// Limits of a path and a checkout, from the rules of "A checkout and its paths".
const (
	maxPathBytes     = 4096
	maxCheckoutBytes = 8192
)

// The fixed sentences of the refusals of this package.
const (
	detailNotFound    = "The path does not exist."
	detailCheckout    = "The machine does not know this checkout."
	detailBadPath     = "The path is not valid."
	detailReadOnly    = "The main checkout is read-only here."
	detailChanged     = "The file changed since you opened it."
	detailTooLarge    = "The file is larger than 64 MiB."
	detailTextLarge   = "The text is larger than 1 MiB."
	detailNotText     = "The file is not a text file."
	detailDirty       = "The checkout has uncommitted changes."
	detailNoMerge     = "No merge is in progress."
	detailGit         = "Git refused the change."
	detailExists      = "The path already exists."
	detailFolderMoved = "The folder changed since you opened it."
	detailConflict    = "The conflict changed."
	detailNotConflict = "The file has no conflict."
	detailOther       = "The machine could not complete the call."
)

// Error is a refusal of a call with its fixed kind and sentence.
type Error struct {
	Kind   linkv1.CallErrorKind
	Detail string
	// Kept names a file beside the target that holds an edit of another program.
	Kept        string
	PreviewPath string
}

func (e *Error) Error() string { return e.Detail }

// CallError returns the contract's form of the refusal.
func (e *Error) CallError() *linkv1.CallError {
	return &linkv1.CallError{Kind: e.Kind, Detail: e.Detail, KeptFile: e.Kept, PreviewPath: e.PreviewPath}
}

func refuse(kind linkv1.CallErrorKind, detail string) *Error {
	return &Error{Kind: kind, Detail: detail}
}

// AsCallError turns any error of this package into the contract's form. An error that is not a
// refusal becomes OTHER with a fixed sentence, so that no text of the file system reaches the server.
func AsCallError(err error) *linkv1.CallError {
	var refusal *Error
	if errors.As(err, &refusal) {
		return refusal.CallError()
	}
	return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailOther).CallError()
}

func notFound() *Error { return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailNotFound) }
func outside() *Error  { return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE, detailBadPath) }
func readOnly() *Error { return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY, detailReadOnly) }
func gitFailed() *Error {
	return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_GIT_FAILED, detailGit)
}

// ValidPath checks a path inside a checkout: relative, with `/`, at most 4,096 bytes, with no empty,
// `.` or `..` element, no zero byte, and no element `.git`. The empty path is the root, which only
// a listing accepts.
func ValidPath(path string) error {
	if path == "" || len(path) > maxPathBytes || strings.IndexByte(path, 0) >= 0 || strings.HasPrefix(path, "/") {
		return outside()
	}
	for element := range strings.SplitSeq(path, "/") {
		if element == "" || element == "." || element == ".." || isGitName(element) ||
			filepath.Separator == '\\' && !platform.WindowsName(element) {
			return outside()
		}
	}
	return nil
}

// isGitName says whether an element names Git's folder. A file system that ignores case reads
// `.GIT` as `.git`, so every spelling counts.
func isGitName(name string) bool {
	if filepath.Separator == '\\' {
		return platform.WindowsGitName(name)
	}
	return strings.EqualFold(name, ".git")
}

// Locator finds saved repositories, checkouts in the workspace, and main checkouts that hold
// an agent's worktree.
type Locator struct {
	// Workspace is the runner's repositories folder, the agent supervisor's workspace.
	Workspace string
	// StateDir is the runner's private state folder.
	StateDir string
	// Busy reports whether an agent on the machine is working in this checkout.
	Busy func(string) bool
	// Git is the Git program. Empty finds `git` on the search path.
	Git string
}

// Checkout is one opened checkout. Close releases it.
type Checkout struct {
	// Path is the checkout's resolved, absolute path.
	Path string
	// ReadOnly is true for a main checkout, which Files and Git only read.
	ReadOnly bool
	root     *os.Root
	git      string
	busy     func(string) bool
	// stateDir is the runner's state folder, which holds the machine's signing key.
	stateDir string
	// between runs before the exchange of a saved file and before its restoration. Only a test sets it.
	between func(step string)
}

// Close releases the checkout.
func (c *Checkout) Close() error {
	if c == nil || c.root == nil {
		return nil
	}
	return c.root.Close()
}

// Open checks a checkout path of a call again and opens it. The path must be absolute and at most
// 8,192 bytes. After its symbolic links are resolved, it must be the top of a Git working tree that
// the runner knows. A path that the runner does not know gets NOT_FOUND.
func (l Locator) Open(ctx context.Context, path string) (*Checkout, error) {
	unknown := refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailCheckout)
	if path == "" || len(path) > maxCheckoutBytes || !filepath.IsAbs(path) || strings.IndexByte(path, 0) >= 0 {
		return nil, unknown
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, unknown
	}
	git := l.git()
	if git == "" {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, "Git is not available on this machine.")
	}
	workspace := l.Workspace
	if workspace != "" {
		if real, err := filepath.EvalSymlinks(workspace); err == nil {
			workspace = real
		}
	}
	top, err := gitOutput(ctx, git, resolved, nil, "rev-parse", "--path-format=absolute", "--show-toplevel")
	if err != nil {
		return nil, unknown
	}
	if real, err := filepath.EvalSymlinks(strings.TrimSpace(string(top))); err != nil || real != resolved {
		return nil, unknown
	}
	place := state.CheckoutPlace(workspace, resolved)
	switch place {
	case state.PlaceWorktree:
	case state.PlaceRepository:
	default:
		if !state.RepositorySaved(l.StateDir, resolved) && !l.holdsAgentWorktree(ctx, git, workspace, resolved) {
			return nil, unknown
		}
		place = state.PlaceRepository
	}
	if place == state.PlaceRepository && !isMainWorktree(ctx, git, resolved) {
		return nil, unknown
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, unknown
	}
	return &Checkout{Path: resolved, ReadOnly: place != state.PlaceWorktree, root: root, git: git, busy: l.Busy, stateDir: l.StateDir}, nil
}

// holdsAgentWorktree says whether the main checkout at path has a linked worktree that the agent supervisor
// made for an agent, so that the runner saved the repository for its agents.
func (l Locator) holdsAgentWorktree(ctx context.Context, git, workspace, path string) bool {
	if workspace == "" {
		return false
	}
	listed, err := gitOutput(ctx, git, path, nil, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return false
	}
	for field := range bytes.SplitSeq(listed, []byte{0}) {
		worktree, ok := bytes.CutPrefix(field, []byte("worktree "))
		if !ok {
			continue
		}
		if state.CheckoutPlace(workspace, string(worktree)) == state.PlaceWorktree {
			return true
		}
	}
	return false
}

// isMainWorktree says whether path is the main working tree of its repository, not a linked one.
func isMainWorktree(ctx context.Context, git, path string) bool {
	out, err := gitOutput(ctx, git, path, nil, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return false
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return len(lines) == 2 && filepath.Clean(lines[0]) == filepath.Clean(lines[1])
}

func (l Locator) git() string {
	if l.Git != "" {
		return l.Git
	}
	return findGit()
}

// writable refuses a change of a main checkout.
func (c *Checkout) writable() error {
	if c.ReadOnly {
		return readOnly()
	}
	return nil
}

// lgtmFolder is the folder of a main checkout that holds the repository's workflow overrides. The
// server writes it through the service stream, so it is the one exception to the read-only main
// checkout (sprint D of part 9 of stage 2).
const lgtmFolder = ".lgtm"

// writableAt refuses a creation, a save or a deletion of path in a main checkout, unless path is
// the folder .lgtm or lies under it, and no element of path is a symbolic link. A link could
// otherwise carry the write into another folder of the checkout. A worktree takes every path.
func (c *Checkout) writableAt(path string) error {
	if !c.ReadOnly {
		return nil
	}
	if path != lgtmFolder && !strings.HasPrefix(path, lgtmFolder+"/") {
		return readOnly()
	}
	if err := ValidPath(path); err != nil {
		return err
	}
	prefix := ""
	for element := range strings.SplitSeq(path, "/") {
		if prefix != "" {
			prefix += "/"
		}
		prefix += element
		info, err := c.root.Lstat(prefix)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fileError(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return readOnly()
		}
	}
	return nil
}

// beneath checks that path names nothing outside the checkout. It does not require the path to
// exist; a missing element is the caller's to report.
func (c *Checkout) beneath(path string) error {
	if err := ValidPath(path); err != nil {
		return err
	}
	return checkBeneath(c.root, c.Path, path)
}

// statPath reads the facts of an entry without following a final symbolic link.
func (c *Checkout) statPath(path string) (os.FileInfo, error) {
	if err := c.beneath(path); err != nil {
		return nil, err
	}
	info, err := c.root.Lstat(path)
	if err != nil {
		return nil, fileError(err)
	}
	return info, nil
}

// fileError maps an error of the file system to a refusal.
func fileError(err error) error {
	var refusal *Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refusal):
		return err
	case errors.Is(err, os.ErrNotExist):
		return notFound()
	case errors.Is(err, os.ErrExist):
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, detailExists)
	case escapes(err):
		return outside()
	default:
		return fmt.Errorf("checkout: %w", err)
	}
}

// escapes says whether os.Root refused a path because it leaves the root. The standard library has
// no exported error for it, so its fixed text is matched.
func escapes(err error) bool {
	return err != nil && strings.Contains(err.Error(), "path escapes from parent")
}

// checkBeneath refuses a path that leaves the checkout through a symbolic link. os.Root follows a
// link only while it stays inside the root, and reports any other as an escape. A missing path is
// not refused here.
func checkBeneath(root *os.Root, _ string, path string) error {
	if _, err := root.Stat(path); escapes(err) {
		return outside()
	}
	parent := pathParent(path)
	if parent == "" {
		return nil
	}
	if _, err := root.Stat(parent); escapes(err) {
		return outside()
	}
	return nil
}

// pathParent returns the folder of a relative path, or the empty string for the root.
func pathParent(path string) string {
	index := strings.LastIndexByte(path, '/')
	if index < 0 {
		return ""
	}
	return path[:index]
}
