//go:build linux || darwin

package agents

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"golang.org/x/sys/unix"
)

var errPromotionConflict = errors.New("The chat's changes conflict with the repository or the project worktree.")

// A zero mode denotes a missing file. In particular, a new empty file has a
// nonzero AfterMode. The ledger records permission bits, never file type bits.
type promotionEdit struct {
	Path                  string
	Before, After         []byte
	BeforeMode, AfterMode os.FileMode
}

func validPromotionPath(path string) bool {
	if checkout.ValidPath(path) != nil || !utf8.ValidString(path) || strings.ContainsRune(path, '\\') {
		return false
	}
	return !strings.ContainsFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
}

func validPromotionEdits(edits []promotionEdit) bool {
	if len(edits) > promotionEditLimit {
		return false
	}
	paths := make(map[string]bool)
	total := 0
	for _, edit := range edits {
		path := strings.ToLower(edit.Path)
		if !validPromotionPath(edit.Path) || paths[path] ||
			!validPromotionImage(edit.Before, edit.BeforeMode) || !validPromotionImage(edit.After, edit.AfterMode) {
			return false
		}
		total += len(edit.Before) + len(edit.After)
		paths[path] = true
	}
	for path := range paths {
		for parent := filepath.Dir(path); parent != "."; parent = filepath.Dir(parent) {
			if paths[parent] {
				return false
			}
		}
	}
	return total <= promotionBytesLimit
}

// Match the bytes against both Git representations, without running a clean
// filter, refreshing the index or touching unrelated paths. A skipped, assumed
// unchanged, staged or unmerged entry fails the exact index comparison.
func promotionBaseMatches(ctx context.Context, git, dir string, edits []promotionEdit) bool {
	if len(edits) == 0 {
		return ctx.Err() == nil
	}
	treeArgs := []string{"--literal-pathspecs", "ls-tree", "-z", "HEAD", "--"}
	indexArgs := []string{"--literal-pathspecs", "ls-files", "-v", "--stage", "-z", "--"}
	ignoreArgs := []string{"check-ignore", "--"}
	want := make(map[string]promotionEdit)
	for _, edit := range edits {
		if !validPromotionPath(edit.Path) {
			return false
		}
		treeArgs = append(treeArgs, edit.Path)
		indexArgs = append(indexArgs, edit.Path)
		if edit.BeforeMode == 0 {
			// A later worktree removal would discard an ignored addition.
			ignoreArgs = append(ignoreArgs, "./"+edit.Path)
		} else {
			want[edit.Path] = edit
		}
	}
	if len(ignoreArgs) > 2 {
		if _, err := worktreeGitOutput(ctx, git, dir, ignoreArgs...); !errors.Is(err, errWorktreeNoResult) {
			return false
		}
	}
	tree, err := worktreeGitOutputLimit(ctx, git, dir, maxWorktreeIndexListing, treeArgs...)
	if err != nil {
		return false
	}
	var expectedIndex strings.Builder
	for entry := range strings.SplitSeq(strings.TrimSuffix(tree, "\x00"), "\x00") {
		if entry == "" {
			continue
		}
		header, path, ok := strings.Cut(entry, "\t")
		edit, found := want[path]
		if !ok || !found {
			return false
		}
		mode := "100644"
		if edit.BeforeMode&0100 != 0 {
			mode = "100755"
		}
		// SHA-1 is Git's original object format. Newer repositories can
		// instead use the 64-digit SHA-256 object names.
		hash := sha1.New()
		if len(header) == len(mode+" blob ")+64 {
			hash = sha256.New()
		}
		fmt.Fprintf(hash, "blob %d\x00", len(edit.Before))
		hash.Write(edit.Before)
		id := fmt.Sprintf("%x", hash.Sum(nil))
		if header != mode+" blob "+id {
			return false
		}
		fmt.Fprintf(&expectedIndex, "H %s %s 0\t%s\x00", mode, id, path)
		delete(want, path)
	}
	index, err := worktreeGitOutputLimit(ctx, git, dir, maxWorktreeIndexListing, indexArgs...)
	return err == nil && len(want) == 0 && index == expectedIndex.String()
}

func promotionRoot(ctx context.Context, dir string) (*os.File, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir || !filepath.IsAbs(dir) {
		return nil, errPromotionConflict
	}
	fd, err := unix.Open(dir, promotionDirFlags, 0)
	if err != nil {
		return nil, errPromotionConflict
	}
	root := os.NewFile(uintptr(fd), dir)
	top, err := worktreeGitPath(ctx, worktreeGit(), dir, "--show-toplevel")
	if err != nil || top != dir || !acpDirectoryMatches(root) {
		root.Close()
		return nil, errPromotionConflict
	}
	return root, nil
}

func checkPromotionSource(ctx context.Context, source string, edits []promotionEdit) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := promotionRoot(ctx, source)
	if err != nil {
		return err
	}
	defer root.Close()
	if !validPromotionEdits(edits) || !promotionBaseMatches(ctx, worktreeGit(), source, edits) {
		return errPromotionConflict
	}
	for _, edit := range edits {
		if !edit.afterMatches(root) {
			return errPromotionConflict
		}
	}
	return ctx.Err()
}

func (edit promotionEdit) afterMatches(dir *os.File) bool {
	data, mode, err := readPromotionFile(dir, edit.Path, promotionFileLimit)
	return err == nil && mode == edit.AfterMode && bytes.Equal(data, edit.After)
}

type promotionOperation uint8

const (
	copyPromotion promotionOperation = iota
	verifyPromotion
	restorePromotion
)

// Stage leaves the repository untouched, even if the server rolls back its
// transaction. Only a durable project start can authorize source cleanup.
func stagePromotion(ctx context.Context, source, target string, edits []promotionEdit) error {
	return transferPromotion(ctx, source, target, edits, copyPromotion)
}

func finishPromotion(ctx context.Context, source, target string, edits []promotionEdit) error {
	return transferPromotion(ctx, source, target, edits, restorePromotion)
}

func transferPromotion(ctx context.Context, source, target string, edits []promotionEdit, operation promotionOperation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validPromotionEdits(edits) || folderWithinWorktree(source, target) || folderWithinWorktree(target, source) {
		return errPromotionConflict
	}
	git := worktreeGit()
	common, err := worktreeGitPath(ctx, git, source, "--git-common-dir")
	if err != nil {
		return errPromotionConflict
	}
	unlock, err := folders.LockWorktreeRepository(ctx, common)
	if err != nil {
		return err
	}
	defer unlock()
	repo, err := promotionRoot(ctx, source)
	if err != nil {
		return err
	}
	defer repo.Close()
	project, err := promotionRoot(ctx, target)
	if err != nil {
		return err
	}
	defer project.Close()
	other, err := worktreeGitPath(ctx, git, target, "--git-common-dir")
	if err != nil || other != common {
		return errPromotionConflict
	}
	gitDir, err := worktreeGitPath(ctx, git, target, "--git-dir")
	if err != nil || gitDir == common {
		return errPromotionConflict
	}
	listed, err := worktreeGitOutput(ctx, git, source, "worktree", "list", "--porcelain", "-z")
	if err != nil || !worktreeListed(listed, target) || !worktreeListed(listed, source) {
		return errPromotionConflict
	}

	finish := operation == restorePromotion
	fixed, changing := repo, project
	if finish {
		fixed, changing = project, repo
	}
	// Only the side being changed may be partway through a replay. Check
	// every path before touching any, then recheck at publication and on exit.
	verify := func(done bool) bool {
		if !promotionBaseMatches(ctx, git, source, edits) || !promotionBaseMatches(ctx, git, target, edits) ||
			!acpDirectoryMatches(fixed) || !acpDirectoryMatches(changing) {
			return false
		}
		for _, edit := range edits {
			_, applied, err := edit.change(changing, finish)
			if err != nil || done && !applied || !edit.afterMatches(fixed) {
				return false
			}
		}
		return true
	}
	// A repeated stage can only attest the completed copy. Even a file
	// restored to its original bytes could be the owner's deliberate edit.
	if operation == verifyPromotion {
		if !verify(true) {
			return errPromotionConflict
		}
		return ctx.Err()
	}
	if !verify(false) {
		return errPromotionConflict
	}
	for _, edit := range edits {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !acpDirectoryMatches(fixed) || !acpDirectoryMatches(changing) || !edit.afterMatches(fixed) {
			return errPromotionConflict
		}
		change, applied, err := edit.change(changing, finish)
		if err != nil || !applied && change.publish(changing) != nil {
			return errPromotionConflict
		}
	}
	if !verify(true) {
		return errPromotionConflict
	}
	return ctx.Err()
}

// change orients the replacement from the observed bytes to the desired bytes.
// A clean, newly created checkout may use a different umask than the source.
func (edit promotionEdit) change(dir *os.File, finish bool) (promotionEdit, bool, error) {
	data, mode, err := readPromotionFile(dir, edit.Path, promotionFileLimit)
	if err != nil {
		return promotionEdit{}, false, err
	}
	if finish {
		edit.Before, edit.After = edit.After, edit.Before
		edit.BeforeMode, edit.AfterMode = edit.AfterMode, edit.BeforeMode
	}
	if mode == edit.AfterMode && bytes.Equal(data, edit.After) {
		return edit, true, nil
	}
	if !finish && mode != 0 && edit.BeforeMode != 0 && mode != edit.BeforeMode {
		// Only admit a mode difference consistent with the checkout's
		// own permissions and the Git entry's executable bit.
		root, err := dir.Stat()
		if err != nil {
			return promotionEdit{}, false, err
		}
		permissions := os.FileMode(0o666)
		if edit.BeforeMode&0o100 != 0 {
			permissions = 0o777
		}
		edit.BeforeMode = root.Mode().Perm() & permissions
	}
	if mode != edit.BeforeMode || !bytes.Equal(data, edit.Before) {
		return promotionEdit{}, false, errPromotionConflict
	}
	return edit, false, nil
}
