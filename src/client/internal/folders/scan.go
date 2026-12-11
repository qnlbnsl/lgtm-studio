package folders

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// The limits of ScanFolder and ListChildren, from the contract of 2026-12-07.
const (
	// ScanDepth is how far below the named folder a scan looks. The named folder is depth 0, so a
	// repository may be the folder itself or a folder up to three levels below it.
	ScanDepth = 3
	// ScanRepositoryLimit is the most repositories that one scan reports.
	ScanRepositoryLimit = 500
	// ScanTimeLimit is how long one scan walks and reads repositories before it stops.
	ScanTimeLimit = 10 * time.Second
	// ChildFolderLimit is the most child folders that ListChildren reports.
	ChildFolderLimit = 1000
	// scanReaders is how many repositories one scan reads at once.
	scanReaders = 4
	// maxGitFileBytes bounds the .git file that a scan reads to tell a linked worktree. Git writes
	// one line, "gitdir: " and a path, and a resolved path holds at most maxResolvedFolderBytes.
	maxGitFileBytes = maxResolvedFolderBytes + 64
)

// scanSkippedFolders are the folders of dependencies and build output that a scan never enters,
// because they hold other people's repositories or copies of them. The list is short on purpose.
// Hidden folders, such as .venv, .git and .cache, are skipped by their leading dot.
var scanSkippedFolders = map[string]bool{
	"node_modules": true, // Node packages
	"vendor":       true, // Go, PHP and Ruby dependencies
	"target":       true, // Rust and Java build output
	"dist":         true, // build output
	"build":        true, // build output
}

// ScanOptions changes the limits of a scan for tests. Zero values use the contract's limits.
type ScanOptions struct {
	Limit           time.Duration
	MaxRepositories int
}

// ScanResult is what ScanFolder found.
type ScanResult struct {
	// ResolvedPath is the scanned folder after following links.
	ResolvedPath string
	// Repositories are sorted by path.
	Repositories []*linkv1.ScannedRepository
	// Cut is true when the cap or the time limit stopped the scan.
	Cut bool
	// Worktrees counts the linked Git worktrees that the scan left out.
	Worktrees int
}

// ScanFolder looks for Git repositories in one folder that the person named, under the rules of
// Inspect: it writes nothing, runs no program of a repository, and makes no network call.
//
// The folder is absolute, "~", or starts with "~/". The scan walks it to ScanDepth. It stops
// descending at a folder that holds a .git entry, a file or a folder, and reports that folder,
// unless the folder is a linked worktree of another repository, which it counts in Worktrees. It
// skips hidden folders and scanSkippedFolders, and it never follows a link below the named folder,
// so it cannot leave the folder or walk in a circle. It reports at most ScanRepositoryLimit
// repositories and stops after ScanTimeLimit; either sets Cut. A discovered checkout whose facts cannot be read is
// reported without details. Adding the repository performs a fresh inspection.
func ScanFolder(ctx context.Context, path, home string, opts ScanOptions) (ScanResult, linkv1.FolderRefusal) {
	limit, most := opts.Limit, opts.MaxRepositories
	if limit <= 0 {
		limit = ScanTimeLimit
	}
	if most <= 0 {
		most = ScanRepositoryLimit
	}
	dir, canonical, refusal := openNamedFolder(ctx, path, home)
	if refusal != folderOK {
		return ScanResult{}, refusal
	}
	// The time limit covers the walk and the reading, not the opening of the named folder.
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	walk := scanWalk{ctx: ctx, most: most}
	walk.visit(dir, canonical, 0)
	_ = dir.Close()
	slices.Sort(walk.found)

	read := make([]*linkv1.ScannedRepository, len(walk.found))
	var next sync.Mutex
	index := 0
	var group sync.WaitGroup
	for range min(scanReaders, len(walk.found)) {
		group.Go(func() {
			for {
				next.Lock()
				i := index
				index++
				next.Unlock()
				if i >= len(walk.found) || ctx.Err() != nil {
					return
				}
				read[i] = scanRepository(ctx, walk.found[i])
			}
		})
	}
	group.Wait()
	result := ScanResult{ResolvedPath: canonical, Cut: walk.cut || ctx.Err() != nil, Worktrees: walk.worktrees}
	for i, repository := range read {
		if repository == nil {
			path := walk.found[i]
			repository = &linkv1.ScannedRepository{Path: path, Name: filepath.Base(path), DetailsUnavailable: true}
		}
		result.Repositories = append(result.Repositories, repository)
	}
	return result, folderOK
}

// openNamedFolder opens a folder under the rules of LookAtFolder.path and returns it with its path
// after following links, or the fixed refusal.
func openNamedFolder(ctx context.Context, path, home string) (*os.File, string, linkv1.FolderRefusal) {
	expanded, ok := expandFolderPath(path, home)
	if !ok {
		return nil, "", folderPathNotUsable
	}
	dir, canonical, err := openFolderDirectory(ctx, expanded)
	if err != nil {
		switch {
		case errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.ENAMETOOLONG):
			return nil, "", folderPathNotUsable
		case errors.Is(err, fs.ErrNotExist):
			return nil, "", folderNotFound
		case errors.Is(err, syscall.ENOTDIR):
			return nil, "", folderNotDirectory
		default:
			return nil, "", folderNotReadable
		}
	}
	if !validFolderPath(canonical, maxResolvedFolderBytes) {
		_ = dir.Close()
		return nil, "", folderPathNotUsable
	}
	return dir, canonical, folderOK
}

type scanWalk struct {
	ctx       context.Context
	most      int
	found     []string
	cut       bool
	worktrees int
}

func (w *scanWalk) stopped() bool {
	if w.ctx.Err() != nil {
		w.cut = true
	}
	return w.cut
}

// visit looks at one open folder at depth, and consumes nothing: the caller closes dir.
func (w *scanWalk) visit(dir *os.File, path string, depth int) {
	if w.stopped() {
		return
	}
	switch scanGitEntry(w.ctx, dir, path) {
	case gitEntryWorktree:
		// A linked worktree is a second working tree of a repository, not a repository of its own.
		w.worktrees++
		return
	case gitEntryRepository:
		association, refusal := checkoutAssociationAt(w.ctx, dir, path)
		if refusal != folderOK || association.gitDir != association.commonDir ||
			!validFolderPath(path, maxResolvedFolderBytes) {
			return
		}
		if len(w.found) == w.most {
			w.cut = true
			return
		}
		w.found = append(w.found, path)
		return
	}
	if depth == ScanDepth {
		return
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return
	}
	slices.Sort(names)
	for _, name := range names {
		if w.stopped() {
			return
		}
		if strings.HasPrefix(name, ".") || scanSkippedFolders[name] || !utf8.ValidString(name) {
			continue
		}
		// O_NOFOLLOW refuses a link, so the walk stays inside the named folder.
		fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		child := os.NewFile(uintptr(fd), name)
		childPath := path + "/" + name
		if path == "/" {
			childPath = "/" + name
		}
		w.visit(child, childPath, depth+1)
		_ = child.Close()
	}
}

// gitEntry is what the .git entry of a folder makes of it during a scan.
type gitEntry int

const (
	// gitEntryNone is a folder without a .git entry.
	gitEntryNone gitEntry = iota
	// gitEntryRepository is a folder with a .git entry that is not a linked worktree.
	gitEntryRepository
	// gitEntryWorktree is a linked worktree that git worktree add made for another repository.
	gitEntryWorktree
)

// scanGitEntry looks at the .git entry of the open folder dir, whose physical path is path,
// without following it. Any .git entry makes the folder a repository, as before, unless the entry
// is a file that marks a linked worktree.
func scanGitEntry(ctx context.Context, dir *os.File, path string) gitEntry {
	var stat unix.Stat_t
	if unix.Fstatat(int(dir.Fd()), ".git", &stat, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return gitEntryNone
	}
	if stat.Mode&unix.S_IFMT == unix.S_IFREG && linkedWorktreeFile(ctx, dir, path) {
		return gitEntryWorktree
	}
	return gitEntryRepository
}

// linkedWorktreeFile reports whether the .git file of the open folder dir, whose physical path is
// path, marks a linked worktree. Git writes "gitdir: " and the worktree's private Git folder, which
// is an entry of the worktrees folder of the repository's Git folder and holds a commondir file
// that names that Git folder. A folder that git init --separate-git-dir made, and a submodule,
// also have a .git file, but their Git folder is not in a worktrees folder and has no commondir
// file, so they stay repositories. The file is read without following a link and within
// maxGitFileBytes, and its target is resolved from the descriptor, as scanRepository resolves it
// for a repository. A file that cannot be read or resolved is not a worktree, so the folder is
// left to scanRepository, as before.
func linkedWorktreeFile(ctx context.Context, dir *os.File, path string) bool {
	file, err := openRegularAt(int(dir.Fd()), ".git", unix.AT_SYMLINK_NOFOLLOW)
	if err != nil {
		return false
	}
	data, _, err := readOpenedFile(ctx, file, maxGitFileBytes)
	target, ok := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), "gitdir: ")
	if err != nil || !ok || !validGitPath(target) {
		return false
	}
	gitFolder, gitDir, err := openFolderDirectoryAt(ctx, dir, path, target)
	if err != nil {
		return false
	}
	defer gitFolder.Close()
	if filepath.Base(filepath.Dir(gitDir)) != "worktrees" {
		return false
	}
	var common unix.Stat_t
	return unix.Fstatat(int(gitFolder.Fd()), "commondir", &common, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		common.Mode&unix.S_IFMT == unix.S_IFREG
}

// scanRepository reads the facts that a scan reports, from local evidence alone, or returns nil.
func scanRepository(ctx context.Context, path string) *linkv1.ScannedRepository {
	dir, physical, err := openFolderDirectory(ctx, path)
	if err != nil || physical != path {
		if err == nil {
			_ = dir.Close()
		}
		return nil
	}
	paths, refusal := locateCheckout(ctx, dir, physical)
	if refusal != folderOK {
		return nil
	}
	checkout, facts, refusal := readResolvedCheckoutWith(ctx, paths, physical, false)
	if refusal != folderOK || facts.GetResolvedPath() != path {
		// A broken .git entry can lead to a repository around the folder, which is not this one.
		return nil
	}
	clean, err := workingTreeClean(ctx, checkout)
	if err != nil {
		return nil
	}
	return &linkv1.ScannedRepository{Path: path, Name: facts.GetName(), Branch: facts.CheckedOutBranch,
		Clean: clean, Remote: facts.Remote}
}

// ListResult is what ListChildren found.
type ListResult struct {
	// ResolvedPath is the listed folder after following links.
	ResolvedPath string
	// Folders are sorted by name in byte order.
	Folders []*linkv1.ChildFolder
	// Cut is true when the folder holds more than the limit of child folders.
	Cut bool
}

// ListChildren lists the child folders of one folder, so that the person can choose where a clone
// goes. It writes nothing. Hidden folders are included, so that a taken name is visible, and a link
// to a folder counts as a folder. A folder is a repository when it holds a .git entry. A name that
// is not valid UTF-8 or longer than 255 bytes is left out. At most ChildFolderLimit folders, the
// first by name, are reported, and Cut says when more exist. Zero for most means that limit.
func ListChildren(ctx context.Context, path, home string, most int) (ListResult, linkv1.FolderRefusal) {
	if most <= 0 {
		most = ChildFolderLimit
	}
	dir, canonical, refusal := openNamedFolder(ctx, path, home)
	if refusal != folderOK {
		return ListResult{}, refusal
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return ListResult{}, folderNotReadable
	}
	slices.Sort(names)
	result := ListResult{ResolvedPath: canonical}
	fd := int(dir.Fd())
	for _, name := range names {
		if ctx.Err() != nil {
			return ListResult{}, folderNotReadable
		}
		if len(name) > 255 || !utf8.ValidString(name) {
			continue
		}
		var stat unix.Stat_t
		// Without AT_SYMLINK_NOFOLLOW a link to a folder counts as a folder.
		if unix.Fstatat(fd, name, &stat, 0) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
			continue
		}
		if len(result.Folders) == most {
			result.Cut = true
			break
		}
		var marker unix.Stat_t
		repository := unix.Fstatat(fd, name+"/.git", &marker, unix.AT_SYMLINK_NOFOLLOW) == nil
		result.Folders = append(result.Folders, &linkv1.ChildFolder{Name: name, IsRepository: repository})
	}
	return result, folderOK
}
