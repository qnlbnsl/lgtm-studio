package labels

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	// archiveFolderName is the folder of the state folder that holds the archived scratch files, one
	// folder per repository.
	archiveFolderName = "scratch-archive"
	// ArchiveAfter and DeleteAfter are the ages of a scratch file's last change at which the client
	// archives it and deletes the archived file: the owner's first proposal of 2026-11-29.
	ArchiveAfter = 7 * 24 * time.Hour
	DeleteAfter  = 30 * 24 * time.Hour
	// SweepInterval is how often the client checks.
	SweepInterval = time.Hour
	// maxArchived bounds the files of one reply of ListArchive.
	maxArchived = 2000
)

// ArchiveFolder returns the archive of one repository: scratch-archive/<repository id>/ in the
// state folder. The repository is named by the folder of its main checkout.
func ArchiveFolder(stateDir, folderID string) string {
	return filepath.Join(stateDir, archiveFolderName, folderID)
}

// Run sweeps at once and then every interval until ctx ends. A failed sweep is logged and the next
// one tries again.
func (s *Store) Run(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		interval = SweepInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Sweep(ctx, time.Now()); err != nil && logger != nil && ctx.Err() == nil {
			logger.Warn("scratch_sweep_failed", "message", "Could not archive or delete every scratch file.")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sweep deletes each archived file whose last change is 30 days old, and then moves each scratch file
// of every checkout of a repository whose last change is 7 days old into the repository's archive,
// under its path. It never follows a link out of a checkout. A main checkout that the rule of
// identity refuses for the record's roots, because it is gone or holds another repository, is
// skipped, and its labels stay for the folder that comes back (review of issue 2033).
func (s *Store) Sweep(ctx context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	failed := deleteOld(filepath.Join(s.state, archiveFolderName), now)
	for _, record := range records(s.state) {
		scratch := record.paths(wordScratch)
		if record.Checkout == "" || len(scratch) == 0 {
			continue
		}
		if !s.identified(ctx, record) {
			continue
		}
		archive := ArchiveFolder(s.state, record.FolderID)
		for _, checkout := range s.worktrees(ctx, record.Checkout) {
			for _, scratchPath := range scratch {
				failed = errors.Join(failed, archiveOld(checkout, scratchPath, archive, now))
			}
		}
	}
	return failed
}

// identified applies the rule of identity to the record's main checkout with the record's roots. A
// record without roots takes the roots that the checkout holds now, so that a later sweep refuses
// another repository at the path.
func (s *Store) identified(ctx context.Context, record Record) bool {
	target := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, RootCommits: record.Roots}
	held, _, _ := folders.OpenAttached(ctx, record.Checkout, target)
	if held == nil {
		return false
	}
	_ = held.Dir.Close()
	if len(record.Roots) == 0 && len(held.Roots) > 0 {
		record.Roots = slices.Clone(held.Roots)
		_ = writeRecord(s.state, record)
	}
	return true
}

// worktrees returns the main checkout and every linked worktree of its repository that exists.
func (s *Store) worktrees(ctx context.Context, main string) []string {
	out := []string{main}
	program := s.Git
	if program == "" {
		program = "git"
	}
	ctx, cancel := context.WithTimeout(ctx, gitLimit)
	defer cancel()
	cmd := execGit(ctx, program, main, "worktree", "list", "--porcelain", "-z")
	listed, err := cmd.Output()
	if err != nil {
		return out
	}
	for field := range strings.SplitSeq(string(listed), "\x00") {
		dir, ok := strings.CutPrefix(field, "worktree ")
		if !ok || !filepath.IsAbs(dir) {
			continue
		}
		dir = resolved(dir)
		if info, err := os.Stat(dir); err == nil && info.IsDir() && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// archiveOld moves the old files of one scratch path of a checkout into the archive.
func archiveOld(checkout, scratchPath, archive string, now time.Time) error {
	root, err := os.OpenRoot(checkout)
	if err != nil {
		return nil
	}
	defer root.Close()
	info, err := root.Lstat(scratchPath)
	if err != nil {
		// A missing path has nothing to archive, and a path that leaves the checkout is never read.
		return nil
	}
	var failed error
	// consider archives one old file and reports whether it moved.
	consider := func(name string, info fs.FileInfo) bool {
		if !info.Mode().IsRegular() || now.Sub(info.ModTime()) < ArchiveAfter {
			return false
		}
		err := moveOut(root, name, filepath.Join(archive, filepath.FromSlash(name)), info)
		failed = errors.Join(failed, err)
		return err == nil
	}
	switch {
	case info.Mode().IsRegular():
		consider(scratchPath, info)
	case info.IsDir():
		var emptied []string
		_ = fs.WalkDir(root.FS(), scratchPath, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return nil
			}
			if info, err := entry.Info(); err == nil && consider(name, info) && path.Dir(name) != scratchPath {
				emptied = append(emptied, path.Dir(name))
			}
			return nil
		})
		// A folder below the labelled folder that the sweep emptied goes too. Remove refuses a
		// folder that still holds anything.
		slices.SortFunc(emptied, func(a, b string) int { return len(b) - len(a) })
		for _, dir := range emptied {
			for ; strings.HasPrefix(dir, scratchPath+"/"); dir = path.Dir(dir) {
				if root.Remove(dir) != nil {
					break
				}
			}
		}
	}
	return failed
}

// moveOut moves the file name of root to target, keeping its last change. The file is renamed
// through the descriptor of its folder, so a link that replaces a folder on the way is not followed.
func moveOut(root *os.Root, name, target string, info fs.FileInfo) error {
	if err := privateFolder(filepath.Dir(target)); err != nil {
		return err
	}
	parent, err := root.Open(path.Dir(name))
	if err != nil {
		return err
	}
	defer parent.Close()
	destination, err := os.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer destination.Close()
	base := path.Base(name)
	err = unix.Renameat(int(parent.Fd()), base, int(destination.Fd()), filepath.Base(target))
	if !errors.Is(err, unix.EXDEV) {
		return err
	}
	// The archive lies on another file system: copy, keep the time, and remove the original.
	source, err := root.Open(name)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := copyInto(target, source, info); err != nil {
		return err
	}
	return unix.Unlinkat(int(parent.Fd()), base, 0)
}

// copyInto writes source into target through a temporary file of target's folder, with the mode and
// the last change of info.
func copyInto(target string, source io.Reader, info fs.FileInfo) error {
	temp, err := os.CreateTemp(filepath.Dir(target), ".archive-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	_, werr := io.Copy(temp, source)
	if werr == nil {
		werr = temp.Sync()
	}
	if cerr := temp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, info.Mode().Perm())
	}
	if werr == nil {
		werr = os.Chtimes(name, info.ModTime(), info.ModTime())
	}
	if werr == nil {
		werr = os.Rename(name, target)
	}
	if werr != nil {
		_ = os.Remove(name)
	}
	return werr
}

// deleteOld deletes each archived file whose last change is 30 days old, and the folders that it
// emptied below each repository's archive.
func deleteOld(top string, now time.Time) error {
	var failed error
	var folders []string
	err := filepath.WalkDir(top, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			if name != top && filepath.Dir(name) != top {
				folders = append(folders, name)
			}
			return nil
		}
		info, err := entry.Info()
		if err == nil && now.Sub(info.ModTime()) >= DeleteAfter {
			failed = errors.Join(failed, os.Remove(name))
		}
		return nil
	})
	slices.Reverse(folders)
	for _, folder := range folders {
		_ = os.Remove(folder)
	}
	return errors.Join(failed, err)
}

// ListArchive lists the archived files of the repository that holds the checkout, sorted by path,
// with their size and last change. A repository without archived files lists none.
func (s *Store) ListArchive(ctx context.Context, checkout string) ([]*linkv1.ArchivedFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, found := s.recordOf(ctx, checkout)
	if !found {
		return nil, nil
	}
	archive := ArchiveFolder(s.state, record.FolderID)
	var files []*linkv1.ArchivedFile
	err := filepath.WalkDir(archive, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".archive-") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(archive, name)
		if err != nil {
			return nil
		}
		files = append(files, &linkv1.ArchivedFile{
			Path: filepath.ToSlash(rel), Size: uint64(info.Size()), ChangedAt: timestamppb.New(info.ModTime()),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b *linkv1.ArchivedFile) int { return strings.Compare(a.GetPath(), b.GetPath()) })
	if len(files) > maxArchived {
		files = files[:maxArchived]
	}
	return files, nil
}

// RestoreArchived moves an archived file of the repository that holds the checkout back to its path
// in that checkout, when the path is free. A taken path gets EXISTS, a file that is not archived
// NOT_FOUND, and a path that leaves the checkout OUTSIDE.
func (s *Store) RestoreArchived(ctx context.Context, checkout, name string) error {
	if err := ValidPath(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, found := s.recordOf(ctx, checkout)
	if !found {
		return notFound()
	}
	archive := ArchiveFolder(s.state, record.FolderID)
	source := filepath.Join(archive, filepath.FromSlash(name))
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() {
		return notFound()
	}
	root, err := os.OpenRoot(resolved(checkout))
	if err != nil {
		return notFound()
	}
	defer root.Close()
	if _, err := root.Lstat(name); err == nil {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, "The path already exists.")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return outside()
	}
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return outside()
		}
	}
	parent, err := root.Open(path.Dir(name))
	if err != nil {
		return outside()
	}
	defer parent.Close()
	from, err := os.Open(filepath.Dir(source))
	if err != nil {
		return err
	}
	defer from.Close()
	err = unix.Renameat(int(from.Fd()), filepath.Base(source), int(parent.Fd()), path.Base(name))
	if errors.Is(err, unix.EXDEV) {
		err = restoreCopy(root, name, source, info)
	}
	if err != nil {
		return err
	}
	// The folders of the archive that the restore emptied go.
	for dir := filepath.Dir(source); dir != archive && strings.HasPrefix(dir, archive+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			break
		}
	}
	return nil
}

// restoreCopy copies an archived file into a checkout on another file system, with its mode and last
// change, and removes the archived file.
func restoreCopy(root *os.Root, name, source string, info fs.FileInfo) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, "The path already exists.")
	}
	_, werr := io.Copy(out, in)
	if werr == nil {
		werr = out.Sync()
	}
	if cerr := out.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = root.Chtimes(name, info.ModTime(), info.ModTime())
	}
	if werr != nil {
		_ = root.Remove(name)
		return werr
	}
	return os.Remove(source)
}
