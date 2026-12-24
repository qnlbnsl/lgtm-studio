package checkout

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Limits of Files, from the rules of "Files".
const (
	maxListEntries = 2000
	maxSearchQuery = 256
	maxSearchPaths = 200
	maxReadPart    = 1 << 20
	maxTextBytes   = 1 << 20
	maxDownload    = 64 << 20
	maxNameBytes   = 255
	sniffBytes     = 512
)

// MaxDesignFileBytes is the most bytes of a save of the design editor (stage 2, part 9, sprint H).
const MaxDesignFileBytes = 64 << 20

// detailDesignLarge refuses a save of the design editor that is too large.
const detailDesignLarge = "The design file is larger than 64 MiB."

// ListFolder lists one folder of the checkout: folders first, then the other entries, each by name
// in byte order, with their Git marks. `.git` is left out. It returns at most 2,000 entries. With a
// commit it lists the folder as the commit holds it.
func (c *Checkout) ListFolder(ctx context.Context, folder string, commit *string) (*linkv1.ListFolderReply, error) {
	if commit != nil {
		return c.listFolderAtCommit(ctx, folder, *commit)
	}
	if folder != "" {
		info, err := c.statFollowing(folder)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, notFound()
		}
	}
	name := folder
	if name == "" {
		name = "."
	}
	dir, err := c.root.Open(name)
	if err != nil {
		return nil, fileError(err)
	}
	entries, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil {
		return nil, fileError(err)
	}
	marks := c.folderMarks(ctx, folder)
	reply := &linkv1.ListFolderReply{}
	for _, entry := range entries {
		if isGitName(entry.Name()) || len(entry.Name()) > maxNameBytes || !utf8.ValidString(entry.Name()) {
			continue
		}
		item := &linkv1.FolderEntry{Name: entry.Name(), Kind: entryKind(entry.Type()), Mark: linkv1.GitMark_GIT_MARK_CLEAN}
		if item.Kind == linkv1.EntryKind_ENTRY_KIND_FILE {
			if info, err := entry.Info(); err == nil {
				item.Size = uint64(max(info.Size(), 0))
			}
		}
		if mark, ok := marks[entry.Name()]; ok {
			item.Mark = mark
		}
		reply.Entries = append(reply.Entries, item)
	}
	return sortEntries(reply), nil
}

// listFolderAtCommit lists the folder of a commit's tree. A path that is no folder there is missing.
func (c *Checkout) listFolderAtCommit(ctx context.Context, folder, commit string) (*linkv1.ListFolderReply, error) {
	if !validObjectName(commit) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
	}
	data, err := c.gitRead(ctx, "ls-tree", "-z", "--long", commit+":"+folder)
	if err != nil {
		return nil, notFound()
	}
	reply := &linkv1.ListFolderReply{}
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00") {
		// "<mode> <type> <object> <size>\t<name>"
		facts, name, _ := strings.Cut(line, "\t")
		fields := strings.Fields(facts)
		if len(fields) != 4 || len(name) > maxNameBytes || !utf8.ValidString(name) {
			continue
		}
		item := &linkv1.FolderEntry{Name: name, Kind: linkv1.EntryKind_ENTRY_KIND_OTHER, Mark: linkv1.GitMark_GIT_MARK_CLEAN}
		switch {
		case fields[1] == "tree":
			item.Kind = linkv1.EntryKind_ENTRY_KIND_FOLDER
		case fields[0] == "120000":
			item.Kind = linkv1.EntryKind_ENTRY_KIND_LINK
		case fields[1] == "blob":
			item.Kind, item.Size = linkv1.EntryKind_ENTRY_KIND_FILE, parseUint(fields[3])
		}
		reply.Entries = append(reply.Entries, item)
	}
	return sortEntries(reply), nil
}

func sortEntries(reply *linkv1.ListFolderReply) *linkv1.ListFolderReply {
	slices.SortFunc(reply.Entries, func(a, b *linkv1.FolderEntry) int {
		aFolder, bFolder := a.Kind == linkv1.EntryKind_ENTRY_KIND_FOLDER, b.Kind == linkv1.EntryKind_ENTRY_KIND_FOLDER
		if aFolder != bFolder {
			if aFolder {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	if len(reply.Entries) > maxListEntries {
		reply.Entries, reply.Truncated = reply.Entries[:maxListEntries], true
	}
	for !fitsMessage(reply) {
		reply.Entries, reply.Truncated = reply.Entries[:len(reply.Entries)*9/10], true
	}
	return reply
}

// CountEntries counts the entries of a folder that a listing shows, without `.git`.
func (c *Checkout) countEntries(folder string) (int, error) {
	dir, err := c.root.Open(folder)
	if err != nil {
		return 0, fileError(err)
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return 0, fileError(err)
	}
	count := 0
	for _, entry := range entries {
		if !isGitName(entry.Name()) {
			count++
		}
	}
	return count, nil
}

func entryKind(mode fs.FileMode) linkv1.EntryKind {
	switch {
	case mode.IsDir():
		return linkv1.EntryKind_ENTRY_KIND_FOLDER
	case mode&fs.ModeSymlink != 0:
		return linkv1.EntryKind_ENTRY_KIND_LINK
	case mode.IsRegular():
		return linkv1.EntryKind_ENTRY_KIND_FILE
	default:
		return linkv1.EntryKind_ENTRY_KIND_OTHER
	}
}

// statFollowing reads the facts of an entry, following links that stay inside the checkout.
func (c *Checkout) statFollowing(path string) (os.FileInfo, error) {
	if err := c.beneath(path); err != nil {
		return nil, err
	}
	info, err := c.root.Stat(path)
	if err != nil {
		return nil, fileError(err)
	}
	return info, nil
}

// SearchFiles finds the paths of tracked files and of untracked files that Git does not ignore that
// contain the query, ignoring case. It returns at most limit paths, and at most 200.
func (c *Checkout) SearchFiles(ctx context.Context, query string, limit uint32) (*linkv1.SearchFilesReply, error) {
	if query == "" || len(query) > maxSearchQuery || !utf8.ValidString(query) || limit < 1 || limit > maxSearchPaths {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The search is not valid.")
	}
	out, err := c.gitRead(ctx, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--deduplicate")
	if err != nil {
		return nil, gitFailed()
	}
	needle := strings.ToLower(query)
	reply := &linkv1.SearchFilesReply{}
	for field := range bytes.SplitSeq(out, []byte{0}) {
		name := string(field)
		if name == "" || ValidPath(name) != nil || !utf8.ValidString(name) || !strings.Contains(strings.ToLower(name), needle) {
			continue
		}
		if len(reply.Paths) == int(limit) {
			reply.Truncated = true
			break
		}
		reply.Paths = append(reply.Paths, name)
	}
	for !fitsMessage(reply) {
		reply.Paths, reply.Truncated = reply.Paths[:len(reply.Paths)*9/10], true
	}
	return reply, nil
}

// FileRead is an opened read of a file: its facts and the bytes of the asked part.
type FileRead struct {
	Info *linkv1.FileInfo
	Data []byte
}

// ResolveObjects reads the object names of paths in a single commit, in request order.
func (c *Checkout) ResolveObjects(ctx context.Context, request *linkv1.ResolveObjects) (*linkv1.ResolvedObjects, error) {
	paths, commit := request.GetPaths(), request.GetCommit()
	if len(paths) > 600 {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The call names too many paths.")
	}
	var input bytes.Buffer
	for _, name := range paths {
		if err := ValidPath(name); err != nil {
			return nil, err
		}
		input.WriteString(commit + ":" + name)
		input.WriteByte(0)
	}
	badCommit := refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
	if !validObjectName(commit) {
		return nil, badCommit
	}
	if resolved, ok := c.resolveCommit(ctx, commit); !ok || resolved != commit {
		return nil, badCommit
	}

	// Nul-terminated input lets Git look up paths containing line breaks. A missing path is
	// echoed exactly, so consume the entire record before reading the next object name.
	output, err := gitOutput(ctx, c.git, c.Path, input.Bytes(), "cat-file", "-z", "--batch-check=%(objectname)")
	if err != nil {
		return nil, gitFailed()
	}
	objects := make([]string, len(paths))
	for i, name := range paths {
		if rest, missing := bytes.CutPrefix(output, []byte(commit+":"+name+" missing\n")); missing {
			output = rest
			continue
		}
		object, rest, ok := bytes.Cut(output, []byte{'\n'})
		if !ok || !validObjectName(string(object)) {
			return nil, gitFailed()
		}
		objects[i], output = string(object), rest
	}
	if len(output) != 0 {
		return nil, gitFailed()
	}
	return &linkv1.ResolvedObjects{Objects: objects}, nil
}

// StatFile returns the same facts as ReadFile, without sending any file bytes.
func (c *Checkout) StatFile(ctx context.Context, request *linkv1.StatFile) (*linkv1.FileInfo, error) {
	read, err := c.ReadFile(ctx, &linkv1.ReadFile{Path: request.GetPath(), Commit: request.Commit})
	if err != nil {
		return nil, err
	}
	return read.Info, nil
}

// resolveFile checks the resolved name so a symbolic link cannot name a file in .git.
func (c *Checkout) resolveFile(name string) (string, error) {
	if err := c.beneath(name); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(c.Path, filepath.FromSlash(name)))
	if err != nil {
		return "", fileError(err)
	}
	relative, err := filepath.Rel(c.Path, resolved)
	if err != nil {
		return "", outside()
	}
	relative = filepath.ToSlash(relative)
	return relative, ValidPath(relative)
}

// ReadFile reads the facts of a file and at most 1 MiB of it from offset, from the working tree or
// at a commit. A file of more than 64 MiB is refused.
func (c *Checkout) ReadFile(ctx context.Context, request *linkv1.ReadFile) (*FileRead, error) {
	if request.GetLength() > maxReadPart {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The part is larger than 1 MiB.")
	}
	if err := ValidPath(request.GetPath()); err != nil {
		return nil, err
	}
	if request.Commit != nil {
		return c.readAtCommit(ctx, request)
	}
	name, err := c.resolveFile(request.GetPath())
	if err != nil {
		return nil, err
	}
	file, err := c.root.Open(name)
	if err != nil {
		return nil, fileError(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fileError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, notFound()
	}
	if info.Size() > maxDownload {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailTooLarge)
	}
	whole, err := io.ReadAll(io.LimitReader(file, maxDownload+1))
	if err != nil {
		return nil, fileError(err)
	}
	if len(whole) > maxDownload {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailTooLarge)
	}
	facts := describe(request.GetPath(), whole)
	facts.ReadOnly = c.writableAt(request.GetPath()) != nil || info.Mode().Perm()&0o200 == 0
	facts.ModifiedAt = timestamppb.New(info.ModTime())
	return &FileRead{Info: facts, Data: part(whole, request.GetOffset(), request.GetLength())}, nil
}

// readAtCommit reads a file as a commit holds it. Such a file is always read-only.
func (c *Checkout) readAtCommit(ctx context.Context, request *linkv1.ReadFile) (*FileRead, error) {
	commit := request.GetCommit()
	if !validObjectName(commit) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
	}
	object := commit + ":" + request.GetPath()
	sizeText, err := c.gitRead(ctx, "cat-file", "-s", object)
	if err != nil {
		return nil, notFound()
	}
	if size := parseUint(strings.TrimSpace(string(sizeText))); size > maxDownload {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailTooLarge)
	}
	whole, err := c.gitRead(ctx, "cat-file", "blob", object)
	if err != nil {
		return nil, notFound()
	}
	facts := describe(request.GetPath(), whole)
	facts.ReadOnly = true
	return &FileRead{Info: facts, Data: part(whole, request.GetOffset(), request.GetLength())}, nil
}

func part(whole []byte, offset, length uint64) []byte {
	if offset >= uint64(len(whole)) {
		return nil
	}
	end := min(offset+length, uint64(len(whole)))
	return whole[offset:end]
}

// describe finds the facts of a file's content: its size, its SHA-256, and its type sniffed from
// the first 512 bytes. A PNG, JPEG, GIF or WebP picture is an image. A file that is valid UTF-8 and
// sniffed as text, or as nothing more specific, is text. Every other file is binary, and so is an
// SVG file, which the page would otherwise draw.
func describe(name string, content []byte) *linkv1.FileInfo {
	sum := sha256.Sum256(content)
	media := http.DetectContentType(content[:min(len(content), sniffBytes)])
	facts := &linkv1.FileInfo{Size: uint64(len(content)), MediaType: media, Sha256: sum[:], Kind: linkv1.FileKind_FILE_KIND_BINARY}
	base, _, _ := strings.Cut(media, ";")
	switch {
	case base == "image/png" || base == "image/jpeg" || base == "image/gif" || base == "image/webp":
		facts.Kind = linkv1.FileKind_FILE_KIND_IMAGE
	case isSVG(name, content):
		facts.MediaType, facts.Kind = "image/svg+xml", linkv1.FileKind_FILE_KIND_BINARY
	case (strings.HasPrefix(base, "text/") || base == "application/octet-stream") &&
		utf8.Valid(content) && bytes.IndexByte(content, 0) < 0:
		facts.Kind = linkv1.FileKind_FILE_KIND_TEXT
	}
	return facts
}

// isSVG says whether a file is an SVG drawing by its name or by its first bytes.
func isSVG(name string, content []byte) bool {
	if strings.EqualFold(path.Ext(name), ".svg") || strings.EqualFold(path.Ext(name), ".svgz") {
		return true
	}
	head := bytes.ToLower(content[:min(len(content), sniffBytes)])
	return bytes.Contains(head, []byte("<svg"))
}

// WriteFile replaces an existing text file with text, when its content is still the one whose
// SHA-256 the page opened. The text is UTF-8 of at most 1 MiB. The runner writes a temporary file
// in the same folder with the file's mode, flushes it to disk, and renames it over the file.
// A save of the design editor replaces an existing file with any bytes of at most 64 MiB, also in
// the main checkout, where a repository's design file lives (stage 2, part 9, sprint H).
func (c *Checkout) WriteFile(request *linkv1.WriteFile, text []byte) (*linkv1.WriteFileReply, error) {
	design := request.GetDesignFile()
	if design {
		if err := ValidPath(request.GetPath()); err != nil {
			return nil, err
		}
		if len(text) > MaxDesignFileBytes || uint64(len(text)) != request.GetSize() {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailDesignLarge)
		}
	} else {
		if err := c.writableAt(request.GetPath()); err != nil {
			return nil, err
		}
		if len(text) > maxTextBytes || uint64(len(text)) != request.GetSize() {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, detailTextLarge)
		}
		if !utf8.Valid(text) {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailNotText)
		}
	}
	name := request.GetPath()
	if design && len(request.BaseSha256) == 0 {
		// An import can recreate a missing drawing at its registered path. Link the
		// flushed temporary file without replacing a concurrent editor save.
		if path.Ext(name) != ".fig" || len(text) == 0 {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadPath)
		}
		if err := c.saveFile(name, text, 0644, true); err != nil {
			return nil, err
		}
		written := sha256.Sum256(text)
		return &linkv1.WriteFileReply{Sha256: written[:]}, nil
	}
	info, err := c.statPath(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() && design {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadPath)
	}
	if !info.Mode().IsRegular() {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailNotText)
	}
	current, err := c.root.ReadFile(name)
	if err != nil {
		return nil, fileError(err)
	}
	sum := sha256.Sum256(current)
	if !bytes.Equal(sum[:], request.GetBaseSha256()) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, detailChanged)
	}
	if err := c.replace(name, text, info.Mode().Perm()); err != nil {
		return nil, err
	}
	written := sha256.Sum256(text)
	return &linkv1.WriteFileReply{Sha256: written[:]}, nil
}

// replace writes data into a temporary file beside name, flushes it, and renames it over name.
func (c *Checkout) replace(name string, data []byte, mode fs.FileMode) error {
	return c.saveFile(name, data, mode, false)
}

func (c *Checkout) saveFile(name string, data []byte, mode fs.FileMode, create bool) error {
	folder := pathParent(name)
	temp := tempName(name)
	file, err := c.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fileError(err)
	}
	failed := func(err error) error {
		_ = file.Close()
		_ = c.root.Remove(temp)
		return fileError(err)
	}
	if _, err := file.Write(data); err != nil {
		return failed(err)
	}
	// The mode of a new file is cut by the umask, so it is set again.
	if err := file.Chmod(mode); err != nil {
		return failed(err)
	}
	if err := file.Sync(); err != nil {
		return failed(err)
	}
	if err := file.Close(); err != nil {
		_ = c.root.Remove(temp)
		return fileError(err)
	}
	if create {
		err := c.root.Link(temp, name)
		_ = c.root.Remove(temp)
		if errors.Is(err, fs.ErrExist) {
			return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, detailChanged)
		}
		if err != nil {
			return fileError(err)
		}
	} else if err := c.root.Rename(temp, name); err != nil {
		_ = c.root.Remove(temp)
		return fileError(err)
	}
	c.syncFolder(folder)
	return nil
}

func tempName(name string) string {
	folder, base := pathParent(name), path.Base(name)
	temp := ".lgtm-save-" + randomSuffix() + "-" + base
	if len(temp) > maxNameBytes {
		temp = temp[:maxNameBytes]
	}
	if folder == "" {
		return temp
	}
	return folder + "/" + temp
}

// syncFolder flushes a folder after a rename, a creation or a removal in it.
func (c *Checkout) syncFolder(folder string) {
	if folder == "" {
		folder = "."
	}
	if dir, err := c.root.Open(folder); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
}

// CreateEntry creates an empty file or an empty folder at a path that does not exist. Its parent
// folder must exist.
func (c *Checkout) CreateEntry(request *linkv1.CreateEntry) error {
	if err := c.writableAt(request.GetPath()); err != nil {
		return err
	}
	name := request.GetPath()
	if err := c.beneath(name); err != nil {
		return err
	}
	if err := c.parentExists(name); err != nil {
		return err
	}
	if _, err := c.root.Lstat(name); err == nil {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, detailExists)
	}
	switch request.GetKind() {
	case linkv1.EntryKind_ENTRY_KIND_FILE:
		file, err := c.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return fileError(err)
		}
		if err := file.Close(); err != nil {
			return fileError(err)
		}
	case linkv1.EntryKind_ENTRY_KIND_FOLDER:
		if err := c.root.Mkdir(name, 0o755); err != nil {
			return fileError(err)
		}
	default:
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The entry kind is not valid.")
	}
	c.syncFolder(pathParent(name))
	return nil
}

// parentExists refuses a path whose parent is not a folder.
func (c *Checkout) parentExists(name string) error {
	parent := pathParent(name)
	if parent == "" {
		return nil
	}
	info, err := c.root.Stat(parent)
	if err != nil {
		return fileError(err)
	}
	if !info.IsDir() {
		return notFound()
	}
	return nil
}

// MoveEntry renames a file or a folder to a path inside the checkout that does not exist. It is a
// rename of the file system, not of Git.
func (c *Checkout) MoveEntry(request *linkv1.MoveEntry) error {
	if err := c.writable(); err != nil {
		return err
	}
	from, to := request.GetFromPath(), request.GetToPath()
	if err := c.beneath(from); err != nil {
		return err
	}
	if err := c.beneath(to); err != nil {
		return err
	}
	if _, err := c.root.Lstat(from); err != nil {
		return fileError(err)
	}
	if err := c.parentExists(to); err != nil {
		return err
	}
	if _, err := c.root.Lstat(to); err == nil {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, detailExists)
	}
	if to == from || strings.HasPrefix(to, from+"/") {
		return outside()
	}
	if err := c.root.Rename(from, to); err != nil {
		return fileError(err)
	}
	c.syncFolder(pathParent(from))
	c.syncFolder(pathParent(to))
	return nil
}

// DeleteEntry removes a file, or a folder with everything in it. For a folder, expected is the
// number of entries that the page showed, and a different number refuses the deletion. A folder that
// holds a `.git` entry anywhere is refused, so that no repository inside is removed.
func (c *Checkout) DeleteEntry(request *linkv1.DeleteEntry) error {
	if err := c.writableAt(request.GetPath()); err != nil {
		return err
	}
	name := request.GetPath()
	info, err := c.statPath(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if err := c.root.Remove(name); err != nil {
			return fileError(err)
		}
		c.syncFolder(pathParent(name))
		return nil
	}
	count, err := c.countEntries(name)
	if err != nil {
		return err
	}
	if count != int(request.GetExpectedEntries()) {
		return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED, detailFolderMoved)
	}
	holdsGit := false
	_ = fs.WalkDir(c.root.FS(), name, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && isGitName(entry.Name()) {
			holdsGit = true
			return fs.SkipAll
		}
		return nil
	})
	if holdsGit {
		return outside()
	}
	if err := c.root.RemoveAll(name); err != nil {
		return fileError(err)
	}
	c.syncFolder(pathParent(name))
	return nil
}

// folderMarks reads the Git marks of the entries of one folder. A folder is marked modified when
// anything inside it changed.
func (c *Checkout) folderMarks(ctx context.Context, folder string) map[string]linkv1.GitMark {
	spec := "."
	if folder != "" {
		spec = folder
	}
	out, err := c.gitRead(ctx, "--literal-pathspecs", "status", "--porcelain=v2", "-z", "--untracked-files=normal", "--ignored", "--", spec)
	if err != nil {
		return nil
	}
	marks := make(map[string]linkv1.GitMark)
	prefix := ""
	if folder != "" {
		prefix = folder + "/"
	}
	for _, entry := range parseStatus(out).entries {
		rest, ok := strings.CutPrefix(entry.path, prefix)
		if !ok || rest == "" {
			continue
		}
		child, below, nested := strings.Cut(strings.TrimSuffix(rest, "/"), "/")
		mark := entry.mark()
		switch {
		case nested && below != "" && mark != linkv1.GitMark_GIT_MARK_IGNORED:
			// Anything changed inside a child folder marks it modified.
			if marks[child] != linkv1.GitMark_GIT_MARK_CONFLICTED {
				marks[child] = linkv1.GitMark_GIT_MARK_MODIFIED
			}
		case !nested:
			if current, seen := marks[child]; !seen || current == linkv1.GitMark_GIT_MARK_IGNORED {
				marks[child] = mark
			}
		}
	}
	return marks
}

// randomSuffix returns a short name part that no other save takes at the same time.
func randomSuffix() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// The codebase map of a checkout (sprint G of part 9 of stage 2): Floorplan's page and its graph.
const (
	mapPage  = "floorplan/index.html"
	mapGraph = "floorplan/graph.json"
	// maxMapGraph is the largest graph whose counts the runner reads.
	maxMapGraph = 32 << 20
)

// StatMap reads the facts of the codebase map: whether its page exists, the page's size and last
// change, and the counts of its graph when the graph is at most 32 MiB. A page or a graph that is
// a symbolic link, lies under one, or is not a regular file counts as absent.
func (c *Checkout) StatMap() (*linkv1.MapStat, error) {
	page, err := c.regularFile(mapPage)
	if err != nil {
		return nil, err
	}
	if page == nil {
		return &linkv1.MapStat{}, nil
	}
	stat := &linkv1.MapStat{Exists: true, Size: uint64(max(page.Size(), 0)), ModifiedAt: timestamppb.New(page.ModTime())}
	stat.Counts = c.mapCounts()
	return stat, nil
}

// regularFile returns the facts of a regular file at path, or nil when the path does not exist, an
// element of it is a symbolic link, or it is not a regular file.
func (c *Checkout) regularFile(path string) (os.FileInfo, error) {
	// Each element is read without following it, and a link ends the walk, so nothing outside the
	// checkout is reached.
	prefix := ""
	var info os.FileInfo
	for element := range strings.SplitSeq(path, "/") {
		if prefix != "" {
			prefix += "/"
		}
		prefix += element
		var err error
		info, err = c.root.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fileError(err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, nil
		}
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	return info, nil
}

// mapCounts reads the counts of Floorplan's graph: meta.generatedAt, meta.counts.files and
// meta.counts.loc, and the numbers of its nodes and links. It returns nil when the graph is absent,
// too large or not valid.
func (c *Checkout) mapCounts() *linkv1.MapCounts {
	info, err := c.regularFile(mapGraph)
	if err != nil || info == nil || info.Size() > maxMapGraph {
		return nil
	}
	file, err := c.root.Open(mapGraph)
	if err != nil {
		return nil
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, maxMapGraph+1))
	if err != nil || len(data) > maxMapGraph {
		return nil
	}
	var graph struct {
		Meta struct {
			GeneratedAt string `json:"generatedAt"`
			Counts      struct {
				Files *float64 `json:"files"`
				Loc   *float64 `json:"loc"`
			} `json:"counts"`
		} `json:"meta"`
		Nodes []json.RawMessage `json:"nodes"`
		Links []json.RawMessage `json:"links"`
	}
	if err := json.Unmarshal(data, &graph); err != nil {
		return nil
	}
	counts := &linkv1.MapCounts{Files: mapCount(graph.Meta.Counts.Files), Lines: mapCount(graph.Meta.Counts.Loc)}
	if at, err := time.Parse(time.RFC3339Nano, graph.Meta.GeneratedAt); err == nil {
		counts.GeneratedAt = timestamppb.New(at)
	}
	if graph.Nodes != nil {
		counts.Parts = mapCount(mapNumber(len(graph.Nodes)))
	}
	if graph.Links != nil {
		counts.Links = mapCount(mapNumber(len(graph.Links)))
	}
	return counts
}

// mapCount turns a number of the graph into a count, or nil when it is not a whole number that fits.
func mapCount(value *float64) *uint32 {
	if value == nil || *value < 0 || *value > math.MaxUint32 || *value != math.Trunc(*value) {
		return nil
	}
	n := uint32(*value)
	return &n
}

func mapNumber(value int) *float64 { number := float64(value); return &number }
