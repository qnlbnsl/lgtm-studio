package folders

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
	// Roots are the folder's root commits when OpenReserved knew them: empty for a folder without a
	// commit and for a shallow history (issue 2033).
	Roots []string

	// reopened says that ReopenReserved rebuilt the Reserved from a record. Its release then
	// requires saved, the Git identity that the start saw. savedDevices says that the saved
	// device numbers still hold, because the machine did not restart since the start.
	reopened     bool
	saved        *GitIdentity
	savedDevices bool
}

// GitIdentity is the Git association that a start saw, in the form that a record keeps across a
// restart of the runner: the paths of the work tree, the Git folder, the common folder and the
// index, and the identities of the .git entry, the Git folder and the common folder.
type GitIdentity struct {
	Root      string       `json:"root"`
	GitDir    string       `json:"git_dir"`
	CommonDir string       `json:"common_dir"`
	IndexPath string       `json:"index_path"`
	Marker    FileIdentity `json:"marker"`
	Git       FileIdentity `json:"git"`
	Common    FileIdentity `json:"common"`
}

// FileIdentity identifies a file or a folder. A folder keeps only its type, its device and its
// inode, because Git writes into it. A .git file or link also keeps its size, its mode and its
// times, so that the same file with other contents differs.
type FileIdentity struct {
	Device   uint64 `json:"device"`
	Inode    uint64 `json:"inode"`
	Mode     uint32 `json:"mode"`
	Size     int64  `json:"size,omitempty"`
	Modified int64  `json:"modified,omitempty"`
	Changed  int64  `json:"changed,omitempty"`
}

// GitIdentity returns the Git association that the start saw, or nil when the Reserved has none.
func (r *Reserved) GitIdentity() *GitIdentity {
	switch {
	case r.start != nil:
		return r.start.identity()
	case r.saved != nil:
		saved := *r.saved
		return &saved
	}
	return nil
}

// ReopenReserved rebuilds the Reserved of a start from its record after a restart of the runner.
// The caller has checked that dir is the recorded folder. Its release requires saved, the Git
// identity that the start saw; without one it reports no first commit. devicesKept says whether
// the saved device numbers still hold: a device number can change at a restart of the machine, so
// after one the release compares the paths, the inodes and the .git file without them.
func ReopenReserved(dir *os.File, path string, branch *string, unborn bool, saved *GitIdentity, devicesKept bool) *Reserved {
	reserved := &Reserved{Dir: dir, Path: path, Branch: branch, Unborn: unborn, reopened: true, savedDevices: devicesKept}
	if saved != nil {
		copied := *saved
		reserved.saved = &copied
	}
	return reserved
}

// OpenBound opens the checkout at path for a change that cannot be undone, such as the scratch
// sweep, which moves and deletes files. It is stricter than the rule of identity: the saved roots
// and the checkout's roots must both be known and share a root, and the checkout's own Git
// association must name commonGit as its common Git folder. A linked worktree passes only through
// Git's own relationship with that folder, so a stale entry of a moved worktree whose path now
// holds another repository is refused (review of issue 2033).
func OpenBound(ctx context.Context, path, commonGit string, saved []string) (*Reserved, error) {
	held, _, err := openReserved(ctx, path, saved)
	if held == nil {
		return nil, err
	}
	if len(saved) == 0 || len(held.Roots) == 0 || !sharesRoot(saved, held.Roots) || held.start == nil ||
		commonGit == "" || resolvedFolder(held.start.commonDir) != resolvedFolder(commonGit) {
		_ = held.Dir.Close()
		return nil, ErrOtherRepository
	}
	return held, nil
}

// CommonGitFolder returns the common Git folder that the open saw, or "" for a Reserved built
// from a record.
func (r *Reserved) CommonGitFolder() string {
	if r == nil || r.start == nil {
		return ""
	}
	return r.start.commonDir
}

// resolvedFolder returns the path with its links resolved, or the cleaned path when it cannot be
// resolved.
func resolvedFolder(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

// openReserved is OpenReserved with the sentence of a refusal (issue 2033). A path that names no
// folder is FOLDER_MISSING with ErrFolderGone. A folder that is not the top of a Git working tree at
// the path is FOLDER_CHANGED with ErrNotGitRepository, and one whose roots the rule of identity
// refuses for saved is FOLDER_CHANGED with ErrOtherRepository. A folder that cannot be opened is
// FOLDER_CHANGED with the error of a folder that cannot be read.
func openReserved(ctx context.Context, path string, saved []string) (*Reserved, linkv1.AgentReportReason, error) {
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	if !validFolderPath(path, maxResolvedFolderBytes) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, changed, ErrNotGitRepository
	}
	fd, err := openAnchoredDirectory(ctx, path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING, ErrFolderGone
	case err != nil:
		return nil, changed, errFolderUnreadable
	}
	dir := os.NewFile(uintptr(fd), path)
	facts, unborn, association, roots := reservedCheckoutFacts(ctx, dir, path)
	if facts == nil {
		_ = dir.Close()
		return nil, changed, ErrNotGitRepository
	}
	if !sharesRoot(saved, roots) {
		_ = dir.Close()
		return nil, changed, ErrOtherRepository
	}
	return &Reserved{Dir: dir, Path: path, Branch: facts.CheckedOutBranch, Unborn: unborn, Roots: roots, start: &association},
		linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED, nil
}

// OpenAttached verifies the exact saved checkout as OpenReserved does, for a command that names
// its folder by target (issues 1718 and 2033), with the target's root commits. An unset target is
// refused with ErrNoTarget before the folder is opened. A refusal carries an error whose text is
// one sentence: ErrFolderGone with FOLDER_MISSING, or ErrNotGitRepository or ErrOtherRepository
// with FOLDER_CHANGED.
func OpenAttached(ctx context.Context, path string, target *linkv1.FolderTarget) (*Reserved, linkv1.AgentReportReason, error) {
	if err := targetShape(target); err != nil {
		return nil, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED, err
	}
	return openReserved(ctx, path, target.GetRootCommits())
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
	facts, unborn, association, _ := reservedCheckoutFacts(ctx, r.Dir, r.Path)
	if facts == nil || unborn || !r.sameStart(association) {
		return nil
	}
	return facts.FirstCommit
}

// sameStart says whether the Git association at the release is the one that the start saw.
func (r *Reserved) sameStart(association checkoutAssociation) bool {
	switch {
	case r.start != nil:
		return r.start.sameAssociation(association)
	case r.reopened:
		return r.saved != nil && r.saved.matches(association, r.savedDevices)
	}
	return true
}

// identity returns the association in the form that a record keeps, or nil when it is incomplete.
func (m checkoutAssociation) identity() *GitIdentity {
	if m.gitInfo.Mode != directoryMode || m.commonInfo.Mode != directoryMode {
		return nil
	}
	marker := FileIdentity{Device: uint64(m.marker.Dev), Inode: m.marker.Ino, Mode: uint32(m.marker.Mode) & modeMask}
	if marker.Mode != directoryMode {
		marker.Mode = uint32(m.marker.Mode)
		marker.Size = m.marker.Size
		marker.Modified, marker.Changed = statNanos(m.marker.Mtim), statNanos(m.marker.Ctim)
	}
	return &GitIdentity{
		Root: m.root, GitDir: m.gitDir, CommonDir: m.commonDir, IndexPath: m.indexPath,
		Marker: marker, Git: m.gitInfo, Common: m.commonInfo,
	}
}

// matches says whether an association at the release is the saved one. Without devices, the
// device numbers are left out, and the paths, the inodes and the .git file still decide.
func (id *GitIdentity) matches(association checkoutAssociation, devices bool) bool {
	current := association.identity()
	if current == nil {
		return false
	}
	saved := *id
	if !devices {
		saved.Marker.Device, saved.Git.Device, saved.Common.Device = 0, 0, 0
		current.Marker.Device, current.Git.Device, current.Common.Device = 0, 0, 0
	}
	return saved == *current
}

// OpenRepositoryRoot resolves the configured creation root and keeps its directory open.
func OpenRepositoryRoot(ctx context.Context, configured string) (*os.File, string, error) {
	if !validFolderPath(configured, maxResolvedFolderBytes) || !filepath.IsAbs(configured) {
		return nil, "", errFolderUnusable
	}
	dir, canonical, err := openFolderDirectory(ctx, configured)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR),
			errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.ENAMETOOLONG):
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

// repositoryRootFor chooses the configured root or resolves the owner's workspace on this runner.
func repositoryRootFor(configured, expected string, workspace bool) (string, string) {
	if !workspace {
		return configured, expected
	}
	expected = filepath.FromSlash(expected)
	if filepath.Clean(expected) != expected {
		return "", ""
	}
	if filepath.IsAbs(expected) {
		return expected, expected
	}
	relative, underHome := strings.CutPrefix(filepath.ToSlash(expected), "~/")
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
// that the checkout no longer uses are refused. It also returns that association, and the root
// commits that all local references and HEAD reach.
//
// Every worktree of a repository shares its references, so another agent's commit can move one while
// they are read. Such a read says nothing about the folder, and it is repeated while the folder keeps
// its Git association (issue 2954).
func reservedCheckoutFacts(ctx context.Context, dir *os.File, path string) (*linkv1.FolderFacts, bool, checkoutAssociation, []string) {
	for reads := 1; ; reads++ {
		facts, unborn, association, roots, moved := readReservedCheckout(ctx, dir, path)
		if facts != nil || !moved || reads == reservedCheckoutReads {
			return facts, unborn, association, roots
		}
	}
}

// reservedCheckoutReads bounds the reads of a checkout whose Git files move under each of them.
const reservedCheckoutReads = 10

// readReservedCheckout reads the facts once. moved says that the read was refused, that a file which
// it had read changed meanwhile, and that the folder still has the Git association of its start.
func readReservedCheckout(ctx context.Context, dir *os.File, path string) (_ *linkv1.FolderFacts, unborn bool, association checkoutAssociation, roots []string, moved bool) {
	if err := accessDirectory(dir, false); err != nil {
		return nil, false, checkoutAssociation{}, nil, false
	}
	association, refusal := reservedCheckoutAssociation(ctx, dir, path)
	if refusal != folderOK {
		return nil, false, checkoutAssociation{}, nil, false
	}
	sameFolder := func() bool {
		current, refusal := reservedCheckoutAssociation(ctx, dir, path)
		return refusal == folderOK && association.sameAssociation(current) && reservedPathMatches(ctx, dir, path)
	}
	paths := association.checkoutPaths
	view, err := newCheckoutView(ctx, paths)
	if err != nil || view.bare {
		return nil, false, association, nil, false
	}
	if view.workTree != "" {
		if folderWithin(paths.gitDir, path) {
			return nil, false, association, nil, false
		}
		view.paths.root = view.workTree
	}
	if view.paths.root != path || view.makeSnapshot() != nil {
		return nil, false, association, nil, false
	}
	defer view.snapshot.cleanup()
	var facts *linkv1.FolderFacts
	var head string
	if err = view.prepare(); err == nil {
		facts, err = view.facts(path)
	}
	if err == nil {
		// A shallow checkout can lack first-commit evidence even when HEAD resolves.
		head, err = view.resolveRef("HEAD")
	}
	if err != nil {
		return nil, false, association, nil, !view.unchanged() && sameFolder()
	}
	if beforeVerify, ok := ctx.Value(reservedCheckoutBeforeVerifyKey{}).(func()); ok {
		beforeVerify()
	}
	if !sameFolder() {
		return nil, false, association, nil, false
	}
	if !view.unchanged() {
		return nil, false, association, nil, ctx.Err() == nil
	}
	return facts, facts.CheckedOutBranch != nil && head == "", association, view.rootCommits, false
}

// reservedCheckoutAssociation resolves the Git association from the held directory and leaves it open.
func reservedCheckoutAssociation(ctx context.Context, dir *os.File, path string) (checkoutAssociation, linkv1.FolderRefusal) {
	// Discovery consumes its descriptor. Duplicate the held directory to keep it open.
	fd, err := duplicateHandle(dir.Fd())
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

func directoryIdentity(dir *os.File) (FileIdentity, error) {
	var stat folderStat
	if statHandle(int(dir.Fd()), &stat) != nil || stat.Mode&modeMask != directoryMode {
		return FileIdentity{}, errFolderUnreadable
	}
	return FileIdentity{Device: uint64(stat.Dev), Inode: stat.Ino, Mode: directoryMode}, nil
}
