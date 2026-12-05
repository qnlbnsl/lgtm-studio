package folders

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The attachment mark tells the folder that was attached from another folder at the same path
// (issue 1718). It is 128 bits from the system's random source, written as 32 lowercase
// hexadecimal characters into the file AttachmentMarkName of the checkout's own Git folder: the
// worktree's own Git folder for a linked worktree. Git never tracks a file there and git status
// never shows it, unless the Git folder lies inside the working tree under another name, which
// is refused. A new clone at the same path has no mark. A folder that is moved keeps its mark, and
// so does a copy that keeps its Git folder, so a mark proves the folder and not the disk.
const (
	// AttachmentMarkName is the name of the mark's file, which the sandbox hides from an agent.
	AttachmentMarkName  = "lgtm-attachment"
	attachmentMarkName  = AttachmentMarkName
	attachmentMarkBytes = 16
	// maxAttachmentMarkFile bounds the read of the file: the mark and a line end.
	maxAttachmentMarkFile = 2*attachmentMarkBytes + 1
	// attachmentMarkMode keeps the mark from other local accounts.
	attachmentMarkMode = 0o600
)

// The sentences of a command that the check of its folder refused. Each error's text is its sentence.
const (
	NotAttachedSentence = "The folder at this path is not the folder that was attached."
	noTargetSentence    = "The command does not say which folder it uses."
	gitFolderSentence   = "The Git folder of this checkout lies inside its working tree under a name that Git can track."
)

var (
	// ErrNotAttached refuses a folder without the mark that the command names, with another mark,
	// or with an entry that holds no mark.
	ErrNotAttached = errors.New(NotAttachedSentence)
	// ErrNoTarget refuses a command that names no folder target or an invalid one.
	ErrNoTarget = errors.New(noTargetSentence)
	// ErrGitFolderTrackable refuses a checkout whose Git folder Git could track.
	ErrGitFolderTrackable = errors.New(gitFolderSentence)

	// errMarkInvalid is an entry of the mark that holds no mark. It is never repaired.
	errMarkInvalid = errors.New("folders: the attachment mark entry holds no mark")
)

// ValidAttachmentMark says whether mark has the form of an attachment mark.
func ValidAttachmentMark(mark string) bool {
	if len(mark) != 2*attachmentMarkBytes {
		return false
	}
	for _, c := range []byte(mark) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Adopt reports a mark that the check of a command's folder adopted for the folder at path, before
// the command uses the folder (issue 1718). A report that fails refuses the folder.
type Adopt func(ctx context.Context, path, mark string) error

// CheckTarget proves, before a command uses the checkout whose working-tree root is path, that it
// is the folder that target names (issue 1718). Every command that runs or writes in a folder
// checks it: a start, an action, a preview, a terminal, a test source pack, a merge, a push and the
// labels of files. An unset target is refused. A worktree target passes. An attached target must
// hold its mark. An attached target without a mark adopts the folder's mark, writing one when the
// folder has none, and reports it with adopt; without adopt, or when the report fails, the folder
// is refused. A refusal is ErrNoTarget, ErrNotAttached or ErrGitFolderTrackable.
func CheckTarget(ctx context.Context, path string, target *linkv1.FolderTarget, adopt Adopt) error {
	if err := targetShape(target); err != nil {
		return err
	}
	if target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		return nil
	}
	if !validFolderPath(path, maxResolvedFolderBytes) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrNotAttached
	}
	paths, refusal := checkoutDirectories(ctx, path)
	if refusal != folderOK {
		return ErrNotAttached
	}
	return checkMark(ctx, path, paths, target, adopt)
}

// targetShape refuses an unset target, an attached target without a valid mark and a target
// without a mark that names one, with ErrNoTarget.
func targetShape(target *linkv1.FolderTarget) error {
	switch target.GetKind() {
	case linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE:
		return nil
	case linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED:
		if ValidAttachmentMark(target.GetAttachmentMark()) {
			return nil
		}
	case linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK:
		if target.AttachmentMark == nil {
			return nil
		}
	}
	return ErrNoTarget
}

// OnlyAttached returns target when it names an attached folder, and nil otherwise. A command that
// only ever uses the attached folder (a merge and its GitHub sync, a push, the labels of files and
// a test source pack) checks OnlyAttached(target), so that it refuses a worktree target as unset.
func OnlyAttached(target *linkv1.FolderTarget) *linkv1.FolderTarget {
	switch target.GetKind() {
	case linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK:
		return target
	}
	return nil
}

// adoptionWait bounds the wait for the report of an adopted mark. A command whose report is not
// numbered in that time is refused, and the next command for the folder adopts the same mark.
const adoptionWait = 5 * time.Second

// ReportThrough is the Adopt that reports an adopted mark with AdoptionEvent through emit, a
// durable emitter of the link that returns the report's number. It waits at most adoptionWait,
// so that a full outbox refuses the command instead of holding its caller.
func ReportThrough(emit func(context.Context, *linkv1.Event) (uint64, error)) Adopt {
	if emit == nil {
		return nil
	}
	return func(ctx context.Context, path, mark string) error {
		ctx, cancel := context.WithTimeout(ctx, adoptionWait)
		defer cancel()
		number, err := emit(ctx, AdoptionEvent(path, mark))
		if err == nil && number == 0 {
			err = ErrNotAttached
		}
		return err
	}
}

// AdoptionEvent is the report of a mark that a check adopted for the folder at path.
func AdoptionEvent(path, mark string) *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AttachmentMarkAdopted{
		AttachmentMarkAdopted: &linkv1.AttachmentMarkAdopted{ResolvedPath: path, AttachmentMark: mark}}}
}

// checkMark is CheckTarget for the checkout at path whose Git association is already resolved.
func checkMark(ctx context.Context, path string, paths checkoutPaths, target *linkv1.FolderTarget, adopt Adopt) error {
	if err := targetShape(target); err != nil {
		return err
	}
	if target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		return nil
	}
	if gitFolderTrackable(paths.root, paths.gitDir) {
		return ErrGitFolderTrackable
	}
	if target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK {
		mark, err := ensureAttachmentMark(ctx, paths.gitDir)
		if err != nil || mark == "" || adopt == nil || adopt(ctx, path, mark) != nil {
			return ErrNotAttached
		}
		return nil
	}
	found, err := readAttachmentMark(ctx, paths.gitDir)
	if err != nil || found != target.GetAttachmentMark() {
		return ErrNotAttached
	}
	return nil
}

// gitFolderTrackable says whether the Git folder gitDir lies inside the working tree root under a
// path that Git could track. Git never tracks a path with a component .git, so the usual .git
// folder and a folder inside it are safe, and so is a Git folder outside the working tree.
func gitFolderTrackable(root, gitDir string) bool {
	if gitDir == root {
		return true
	}
	if !folderWithin(root, gitDir) {
		return false
	}
	for _, part := range strings.Split(strings.TrimPrefix(gitDir, strings.TrimSuffix(root, "/")+"/"), "/") {
		if part == ".git" {
			return false
		}
	}
	return true
}

// readAttachmentMarkAt reads the mark from the open Git folder gitFD. A missing entry gives no mark
// and no error. An entry that is not a regular file or does not hold a mark is errMarkInvalid.
func readAttachmentMarkAt(ctx context.Context, gitFD int) (string, error) {
	var stat unix.Stat_t
	switch err := unix.Fstatat(gitFD, attachmentMarkName, &stat, unix.AT_SYMLINK_NOFOLLOW); {
	case errors.Is(err, syscall.ENOENT):
		return "", nil
	case err != nil:
		return "", errFolderUnreadable
	case stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Size > maxAttachmentMarkFile:
		return "", errMarkInvalid
	}
	file, err := openRegularAt(gitFD, attachmentMarkName, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, syscall.ENOENT) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	data, _, err := readOpenedFile(ctx, file, maxAttachmentMarkFile)
	if err != nil {
		return "", err
	}
	mark := strings.TrimSuffix(string(data), "\n")
	if !ValidAttachmentMark(mark) {
		return "", errMarkInvalid
	}
	return mark, nil
}

// ensureAttachmentMarkAt returns the mark of the open Git folder gitFD, and writes a new mark
// first when the folder has none. The new mark is written to a temporary file and linked into
// place, which never replaces an entry, so a reader never sees part of a mark and two writers
// agree on one mark. An entry that holds no mark is errMarkInvalid and stays as it is.
func ensureAttachmentMarkAt(ctx context.Context, gitFD int) (string, error) {
	mark, err := readAttachmentMarkAt(ctx, gitFD)
	if err != nil || mark != "" {
		return mark, err
	}
	var random [attachmentMarkBytes]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	mark = hex.EncodeToString(random[:])
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	temporary := attachmentMarkName + ".tmp-" + hex.EncodeToString(suffix[:])
	fd, err := unix.Openat(gitFD, temporary,
		unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, attachmentMarkMode)
	if err != nil {
		return "", err
	}
	defer func() { _ = unix.Unlinkat(gitFD, temporary, 0) }()
	content := []byte(mark + "\n")
	written, err := unix.Write(fd, content)
	if err == nil && written != len(content) {
		err = syscall.EIO
	}
	if err == nil {
		// The mode survives a umask that the creation would apply.
		err = unix.Fchmod(fd, attachmentMarkMode)
	}
	if err == nil {
		err = unix.Fsync(fd)
	}
	if closeErr := unix.Close(fd); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	switch err := unix.Linkat(gitFD, temporary, gitFD, attachmentMarkName, 0); {
	case errors.Is(err, syscall.EEXIST):
		// Another writer placed its mark first, which this one adopts.
		return readAttachmentMarkAt(ctx, gitFD)
	case err != nil:
		return "", err
	}
	if err := unix.Fsync(gitFD); err != nil {
		return "", err
	}
	return mark, ctx.Err()
}

// ensureAttachmentMark returns the mark of the Git folder at gitDir and writes one when it has none.
func ensureAttachmentMark(ctx context.Context, gitDir string) (string, error) {
	fd, err := openAnchoredDirectory(ctx, gitDir)
	if err != nil {
		return "", err
	}
	defer unix.Close(fd)
	return ensureAttachmentMarkAt(ctx, fd)
}

// readAttachmentMark returns the mark of the Git folder at gitDir, or no mark.
func readAttachmentMark(ctx context.Context, gitDir string) (string, error) {
	fd, err := openAnchoredDirectory(ctx, gitDir)
	if err != nil {
		return "", err
	}
	defer unix.Close(fd)
	return readAttachmentMarkAt(ctx, fd)
}
