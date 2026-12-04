package folders

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// Reserved holds the checkout at its saved path. The caller owns Dir and keeps it open through cleanup.
type Reserved struct {
	Dir    *os.File
	Path   string
	Branch *string
	Unborn bool

	// start is the Git association that OpenReserved saw: the .git entry, the Git folder and the
	// common folder. A Reserved that a caller builds from a saved record has none.
	start *checkoutAssociation
}

// OpenReserved verifies the exact saved checkout and keeps its directory open for launch.
func OpenReserved(ctx context.Context, path string, firstCommit *string) (*Reserved, linkv1.AgentReportReason) {
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	if !validFolderPath(path, maxResolvedFolderBytes) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, changed
	}
	fd, err := openAnchoredDirectory(ctx, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING
	}
	if err != nil {
		return nil, changed
	}
	dir := os.NewFile(uintptr(fd), path)
	facts, unborn, association := reservedCheckoutFacts(ctx, dir, path)
	if facts == nil || !matchesReservedCommit(facts.FirstCommit, firstCommit, unborn) {
		_ = dir.Close()
		return nil, changed
	}
	return &Reserved{Dir: dir, Path: path, Branch: facts.CheckedOutBranch, Unborn: unborn, start: &association},
		linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
}

func matchesReservedCommit(actual, expected *string, unborn bool) bool {
	if expected == nil {
		return unborn && actual == nil
	}
	return !unborn && actual != nil && *actual == *expected
}

// FirstCommitAtRelease observes the first commit of an initially unborn checkout after group exit.
//
// When OpenReserved opened the checkout, the release requires the .git entry, the Git folder and
// the common folder that the start saw. New commits are allowed, because they change the
// folders' contents and not their identity.
func (r *Reserved) FirstCommitAtRelease(ctx context.Context) *string {
	if !r.Unborn || !reservedPathMatches(ctx, r.Dir, r.Path) {
		return nil
	}
	facts, unborn, association := reservedCheckoutFacts(ctx, r.Dir, r.Path)
	if facts == nil || unborn || r.start != nil && !r.start.sameAssociation(association) {
		return nil
	}
	return facts.FirstCommit
}

// OpenRepositoryRoot resolves the configured creation root and keeps its directory open.
func OpenRepositoryRoot(ctx context.Context, configured string) (*os.File, string, error) {
	if !validFolderPath(configured, maxResolvedFolderBytes) || !filepath.IsAbs(configured) {
		return nil, "", errFolderUnusable
	}
	dir, canonical, err := openFolderDirectory(ctx, configured)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, unix.ENOTDIR),
			errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENAMETOOLONG):
			return nil, "", errFolderUnusable
		default:
			return nil, "", errFolderUnreadable
		}
	}
	if !validFolderPath(canonical, maxResolvedFolderBytes) || !reservedPathMatches(ctx, dir, canonical) {
		_ = dir.Close()
		return nil, "", errFolderUnusable
	}
	return dir, canonical, nil
}

// repositoryRootFor chooses the configured root or resolves the owner's workspace on this client.
func repositoryRootFor(configured, expected string, workspace bool) (string, string) {
	if !workspace {
		return configured, expected
	}
	if filepath.Clean(expected) != expected {
		return "", ""
	}
	if filepath.IsAbs(expected) {
		return expected, expected
	}
	relative, underHome := strings.CutPrefix(expected, "~/")
	if expected != "~" && !underHome {
		return "", ""
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", ""
	}
	if !underHome {
		relative = ""
	}
	root := filepath.Join(home, relative)
	return root, root
}

// reservedCheckoutBeforeVerifyKey keys a func() in a context that runs once per observation,
// after the facts are read and before the final verification. Only tests set it; no production
// caller does.
type reservedCheckoutBeforeVerifyKey struct{}

// reservedCheckoutFacts reads the facts of the checkout in the held directory. The final
// verification resolves the Git association from the held directory again and requires the same
// .git entry, the same Git folder and the same common folder, so that facts read from metadata
// that the checkout no longer uses are refused. It also returns that association.
func reservedCheckoutFacts(ctx context.Context, dir *os.File, path string) (*linkv1.FolderFacts, bool, checkoutAssociation) {
	if err := unix.Faccessat(int(dir.Fd()), ".", unix.R_OK|unix.X_OK, unix.AT_EACCESS); err != nil {
		return nil, false, checkoutAssociation{}
	}
	association, refusal := reservedCheckoutAssociation(ctx, dir, path)
	if refusal != folderOK {
		return nil, false, checkoutAssociation{}
	}
	paths := association.checkoutPaths
	view, err := newCheckoutView(ctx, paths)
	if err != nil || view.bare {
		return nil, false, association
	}
	if view.workTree != "" {
		if folderWithin(paths.gitDir, path) {
			return nil, false, association
		}
		view.paths.root = view.workTree
	}
	if view.paths.root != path || view.makeSnapshot() != nil {
		return nil, false, association
	}
	defer view.snapshot.cleanup()
	if err := view.prepare(); err != nil {
		return nil, false, association
	}
	facts, err := view.facts(path)
	if err != nil {
		return nil, false, association
	}
	// A shallow checkout can lack first-commit evidence even when HEAD resolves.
	head, err := view.resolveRef("HEAD")
	if err != nil {
		return nil, false, association
	}
	if beforeVerify, ok := ctx.Value(reservedCheckoutBeforeVerifyKey{}).(func()); ok {
		beforeVerify()
	}
	current, refusal := reservedCheckoutAssociation(ctx, dir, path)
	if refusal != folderOK || !association.sameAssociation(current) || !view.unchanged() ||
		!reservedPathMatches(ctx, dir, path) {
		return nil, false, association
	}
	return facts, facts.CheckedOutBranch != nil && head == "", association
}

// reservedCheckoutAssociation resolves the Git association from the held directory and leaves it open.
func reservedCheckoutAssociation(ctx context.Context, dir *os.File, path string) (checkoutAssociation, linkv1.FolderRefusal) {
	// Discovery consumes its descriptor. Duplicate the held directory to keep it open.
	fd, err := unix.FcntlInt(dir.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return checkoutAssociation{}, folderNotReadable
	}
	return locateCheckoutAssociation(ctx, os.NewFile(uintptr(fd), path), path)
}

func reservedPathMatches(ctx context.Context, held *os.File, path string) bool {
	heldInfo, err := held.Stat()
	if err != nil || !heldInfo.IsDir() || ctx.Err() != nil {
		return false
	}
	fd, err := openAnchoredDirectory(ctx, path)
	if err != nil {
		return false
	}
	named := os.NewFile(uintptr(fd), path)
	defer named.Close()
	namedInfo, err := named.Stat()
	return err == nil && os.SameFile(heldInfo, namedInfo) && ctx.Err() == nil
}
