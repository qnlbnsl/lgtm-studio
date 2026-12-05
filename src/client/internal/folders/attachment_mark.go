package folders

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// The attachment mark tells the folder that was attached from another folder at the same path
// (issue 1718). It is 128 bits from the system's random source, written as 32 lowercase
// hexadecimal characters into the file attachmentMarkName of the checkout's own Git folder: the
// worktree's own Git folder for a linked worktree. Git never tracks a file there and git status
// never shows it. A new clone at the same path has no mark. A folder that is moved keeps its mark,
// and so does a copy that keeps its Git folder, so a mark proves the folder and not the disk.
const (
	attachmentMarkName  = "lgtm-attachment"
	attachmentMarkBytes = 16
	// maxAttachmentMarkFile bounds the read of the file: the mark and a line end.
	maxAttachmentMarkFile = 2*attachmentMarkBytes + 1
)

// NotAttachedSentence is the error message of a start refused because the folder at its path has
// no attachment mark or another one.
const NotAttachedSentence = "The folder at this path is not the folder that was attached."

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

// readAttachmentMarkAt reads the mark from the open Git folder gitFD. A missing entry, an entry
// that is not a regular file and a file that does not hold a mark give no mark and no error.
func readAttachmentMarkAt(ctx context.Context, gitFD int) (string, error) {
	var stat unix.Stat_t
	switch err := unix.Fstatat(gitFD, attachmentMarkName, &stat, unix.AT_SYMLINK_NOFOLLOW); {
	case errors.Is(err, syscall.ENOENT):
		return "", nil
	case err != nil:
		return "", errFolderUnreadable
	case stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Size > maxAttachmentMarkFile:
		return "", nil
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
		return "", nil
	}
	return mark, nil
}

// ensureAttachmentMarkAt returns the mark of the open Git folder gitFD, and writes a new mark
// first when the folder has none. The new mark is written to a temporary file and linked into
// place, so that a reader never sees part of a mark and two writers agree on one mark.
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
		unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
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
		// Another inspection wrote its mark first, or the entry holds no mark. The folder keeps a
		// mark that it already has, and an entry without one is replaced.
		existing, readErr := readAttachmentMarkAt(ctx, gitFD)
		if readErr != nil || existing != "" {
			return existing, readErr
		}
		if err := unix.Renameat(gitFD, temporary, gitFD, attachmentMarkName); err != nil {
			return "", err
		}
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
