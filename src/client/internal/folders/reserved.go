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
	// reopened says that ReopenReserved rebuilt the Reserved from a record. Its release then
	// requires saved, the Git identity that the start saw. savedDevices says that the saved
	// device numbers still hold, because the machine did not restart since the start.
	reopened     bool
	saved        *GitIdentity
	savedDevices bool
}

// GitIdentity is the Git association that a start saw, in the form that a record keeps across a
// restart of the client: the paths of the work tree, the Git folder, the common folder and the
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

// ReopenReserved rebuilds the Reserved of a start from its record after a restart of the client.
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

// OpenAttached verifies the exact saved checkout as OpenReserved does, and then that it is the
// folder that target names, with the check of CheckTarget and its report of an adopted mark (issue
// 1718). An unset target is refused before the folder is opened. A refusal of the target is
// FOLDER_CHANGED with an error whose text is one sentence.
func OpenAttached(ctx context.Context, path string, firstCommit *string, target *linkv1.FolderTarget, adopt Adopt) (*Reserved, linkv1.AgentReportReason, error) {
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	if err := targetShape(target); err != nil {
		return nil, changed, err
	}
	reserved, reason := OpenReserved(ctx, path, firstCommit)
	if reserved == nil {
		return nil, reason, nil
	}
	err := checkMark(ctx, path, reserved.start.checkoutPaths, target, adopt)
	if err == nil && !reservedPathMatches(ctx, reserved.Dir, path) {
		err = ErrNotAttached
	}
	if err != nil {
		_ = reserved.Dir.Close()
		return nil, changed, err
	}
	return reserved, reason, nil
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
	git, gitOK := folderStat(m.gitInfo)
	common, commonOK := folderStat(m.commonInfo)
	if !gitOK || !commonOK {
		return nil
	}
	marker := FileIdentity{Device: uint64(m.marker.Dev), Inode: m.marker.Ino, Mode: uint32(m.marker.Mode) & unix.S_IFMT}
	if marker.Mode != unix.S_IFDIR {
		marker.Mode = uint32(m.marker.Mode)
		marker.Size = m.marker.Size
		marker.Modified, marker.Changed = unix.TimespecToNsec(m.marker.Mtim), unix.TimespecToNsec(m.marker.Ctim)
	}
	return &GitIdentity{
		Root: m.root, GitDir: m.gitDir, CommonDir: m.commonDir, IndexPath: m.indexPath,
		Marker: marker, Git: git, Common: common,
	}
}

// folderStat returns the identity of a folder that Stat described.
func folderStat(info fs.FileInfo) (FileIdentity, bool) {
	if info == nil || !info.IsDir() {
		return FileIdentity{}, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return FileIdentity{}, false
	}
	return FileIdentity{Device: uint64(stat.Dev), Inode: stat.Ino, Mode: unix.S_IFDIR}, true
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
