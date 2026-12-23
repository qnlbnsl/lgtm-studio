package architecture

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Limits of the list of tracked files.
const (
	// maxListedFiles is the most tracked files that a scan lists. A larger repository is cut, and
	// the scan says so.
	maxListedFiles = 250_000
	// maxDirtyPaths is the most paths of ArchitectureScan.dirty_paths.
	maxDirtyPaths = 2000
	// maxHashBytes is the largest modified file whose content is hashed. A larger one is told
	// apart by its size and its time.
	maxHashBytes = 64 << 20
)

// The kinds of a tracked entry.
const (
	entryRegular = iota
	// entrySymlink is a symbolic link. The scan lists it and never follows it.
	entrySymlink
	// entryOther is a tracked path that is no regular file in the working tree now.
	entryOther
)

// record is one tracked file of the working tree.
type record struct {
	Path string
	// Hash is the content hash: Git's blob name of the content in hexadecimal. A modified file that
	// the scan may not open, or that is too large to hash, has a name made of its size and time.
	Hash  string
	Size  int64
	Kind  int
	Dirty bool
}

// inventory is the list of the tracked files of a checkout with its state in Git.
type inventory struct {
	Revision    string
	Branch      string
	Dirty       bool
	DirtyPaths  []string
	Files       []record
	Fingerprint string
	Bytes       uint64
	// Submodules are the tracked folders of other repositories. The scan does not enter them.
	Submodules []string
	// Missing are tracked files that the working tree does not hold.
	Missing []string
	// Cut is true when the repository tracks more files than the scan lists.
	Cut bool
	// Opened counts the modified files whose content was hashed.
	Opened int
}

// opener opens one tracked file below the checkout's root. Tests replace it to see which files a
// scan opens.
type opener func(root *os.Root, name string) (*os.File, error)

func openTracked(root *os.Root, name string) (*os.File, error) { return root.Open(name) }

// takeInventory lists the tracked files of the working tree at dir with their content hashes.
// It asks Git for the index and for the files that differ from it, and it reads only files that
// Git reports as modified, to hash them. It never opens a private file, never follows a symbolic
// link, and never reads a file that Git does not track.
func takeInventory(ctx context.Context, dir string, root *os.Root, open opener) (*inventory, error) {
	listed, err := gitOutput(ctx, dir, "ls-files", "-s", "-z")
	if err != nil {
		if errors.Is(err, errNoGit) || ctx.Err() != nil {
			return nil, err
		}
		return nil, ErrNotCheckout
	}
	// Git searches parent folders. A subfolder is a valid scan root when it
	// contains tracked paths. An empty index is valid at the checkout root.
	if len(listed) == 0 {
		prefix, err := gitOutput(ctx, dir, "rev-parse", "--show-prefix")
		if err != nil {
			return nil, err
		}
		if len(bytes.TrimSpace(prefix)) != 0 {
			return nil, ErrNotCheckout
		}
	}
	inv := &inventory{}
	if out, err := gitOutput(ctx, dir, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		inv.Revision = strings.TrimSpace(string(out))
	}
	if out, err := gitOutput(ctx, dir, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		inv.Branch = strings.TrimSpace(string(out))
	}

	type indexEntry struct {
		path, hash string
		mode       string
		conflict   bool
	}
	var entries []indexEntry
	seen := map[string]int{}
	for _, field := range bytes.Split(listed, []byte{0}) {
		if len(field) == 0 {
			continue
		}
		head, name, ok := bytes.Cut(field, []byte{'\t'})
		parts := strings.Fields(string(head))
		if !ok || len(parts) != 3 || len(name) == 0 {
			continue
		}
		p := string(name)
		if !validTrackedPath(p) {
			continue
		}
		if at, again := seen[p]; again {
			// A path with several stages is in conflict. Its content is whatever the tree holds.
			entries[at].conflict = true
			continue
		}
		seen[p] = len(entries)
		entries = append(entries, indexEntry{path: p, hash: parts[1], mode: parts[0], conflict: parts[2] != "0"})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	if len(entries) > maxListedFiles {
		entries, inv.Cut = entries[:maxListedFiles], true
	}

	modified := map[string]bool{}
	if out, err := gitOutput(ctx, dir, "diff-files", "-z", "--name-only", "--relative", "--ignore-submodules=all"); err == nil {
		for _, name := range bytes.Split(out, []byte{0}) {
			if len(name) > 0 {
				modified[string(name)] = true
			}
		}
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	} else {
		return nil, errors.New("architecture: Git could not compare the working tree with its index")
	}
	staged := map[string]bool{}
	if inv.Revision != "" {
		out, err := gitOutput(ctx, dir, "diff-index", "--cached", "-z", "--name-only", "--relative", "--ignore-submodules=all", "HEAD")
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("architecture: Git could not compare the index with the commit")
		}
		for _, name := range bytes.Split(out, []byte{0}) {
			if len(name) > 0 {
				staged[string(name)] = true
			}
		}
	}

	dirty := map[string]bool{}
	for name := range staged {
		dirty[name] = true
	}
	inv.Files = make([]record, 0, len(entries))
	for i, entry := range entries {
		if i%512 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if entry.mode == "160000" {
			inv.Submodules = append(inv.Submodules, entry.path)
			continue
		}
		info, err := root.Lstat(entry.path)
		if err != nil {
			inv.Missing = append(inv.Missing, entry.path)
			if modified[entry.path] || entry.conflict {
				dirty[entry.path] = true
			}
			continue
		}
		rec := record{Path: entry.path, Hash: entry.hash, Size: info.Size()}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			rec.Kind = entrySymlink
		case !info.Mode().IsRegular():
			rec.Kind = entryOther
		}
		changed := modified[entry.path] || entry.conflict || (rec.Kind == entryRegular) != (entry.mode != "120000")
		if changed {
			switch {
			case rec.Kind != entryRegular || IsPrivate(entry.path) || info.Size() > maxHashBytes:
				// The scan must not open this file, so its size and its time stand for its content.
				rec.Hash = fmt.Sprintf("stat:%d:%d", info.Size(), info.ModTime().UnixNano())
			default:
				sum, err := blobHash(root, entry.path, len(entry.hash), open)
				inv.Opened++
				if err != nil {
					rec.Hash = fmt.Sprintf("stat:%d:%d", info.Size(), info.ModTime().UnixNano())
				} else {
					rec.Hash = sum
				}
			}
			if rec.Hash != entry.hash {
				rec.Dirty = true
				dirty[entry.path] = true
			}
		}
		if staged[entry.path] {
			rec.Dirty = true
		}
		inv.Bytes += uint64(max(rec.Size, 0))
		inv.Files = append(inv.Files, rec)
	}
	if inv.Revision == "" && len(entries) > 0 {
		inv.Dirty = true
	}
	for name := range dirty {
		inv.DirtyPaths = append(inv.DirtyPaths, name)
	}
	sort.Strings(inv.DirtyPaths)
	inv.Dirty = inv.Dirty || len(inv.DirtyPaths) > 0
	if len(inv.DirtyPaths) > maxDirtyPaths {
		inv.DirtyPaths = inv.DirtyPaths[:maxDirtyPaths]
	}
	inv.Fingerprint = fingerprintOf(inv.Files)
	return inv, nil
}

// fingerprintOf is the SHA-256, in hexadecimal, of every path and content hash in path order.
func fingerprintOf(files []record) string {
	sum := sha256.New()
	for _, file := range files {
		io.WriteString(sum, file.Path)
		sum.Write([]byte{0})
		io.WriteString(sum, file.Hash)
		sum.Write([]byte{'\n'})
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// validTrackedPath accepts a relative path with forward slashes that stays inside the checkout.
func validTrackedPath(name string) bool {
	if name == "" || len(name) > 4096 || strings.HasPrefix(name, "/") || strings.IndexByte(name, 0) >= 0 {
		return false
	}
	for element := range strings.SplitSeq(name, "/") {
		if element == "" || element == "." || element == ".." || strings.EqualFold(element, ".git") {
			return false
		}
	}
	return true
}

// blobHash hashes a file as Git names a blob of its content. The length of the index's own name
// tells whether the repository uses SHA-1 or SHA-256.
func blobHash(root *os.Root, name string, hexLength int, open opener) (string, error) {
	file, err := open(root, name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("architecture: not a regular file")
	}
	var sum hash.Hash
	if hexLength == 64 {
		sum = sha256.New()
	} else {
		sum = sha1.New()
	}
	io.WriteString(sum, "blob "+strconv.FormatInt(info.Size(), 10))
	sum.Write([]byte{0})
	if n, err := io.Copy(sum, io.LimitReader(file, info.Size())); err != nil || n != info.Size() {
		return "", errors.New("architecture: the file changed while it was read")
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// contentHash hashes content as Git names a blob of it.
func contentHash(content []byte, hexLength int) string {
	var sum hash.Hash
	if hexLength == 64 {
		sum = sha256.New()
	} else {
		sum = sha1.New()
	}
	io.WriteString(sum, "blob "+strconv.Itoa(len(content)))
	sum.Write([]byte{0})
	sum.Write(content)
	return hex.EncodeToString(sum.Sum(nil))
}
