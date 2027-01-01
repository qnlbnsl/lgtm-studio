package checkout

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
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

// ResolveObjects reads the object names of paths in a single commit, in request order. The trees of the
// commit name them, so a file counts also when a partial clone lacks its content. A tree that cannot be
// read is an error, because it does not say that a path is missing.
func (c *Checkout) ResolveObjects(ctx context.Context, request *linkv1.ResolveObjects) (*linkv1.ResolvedObjects, error) {
	paths, commit := request.GetPaths(), request.GetCommit()
	if len(paths) > 600 || len(request.Declarations) > 0 && len(request.Declarations) != len(paths) {
		return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The call names too many paths.")
	}
	for _, name := range paths {
		if err := ValidPath(name); err != nil {
			return nil, err
		}
	}
	badCommit := refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The commit does not exist.")
	if !validObjectName(commit) {
		return nil, badCommit
	}
	// The name of a tag resolves to another name.
	if resolved, err := c.gitRead(ctx, "--no-replace-objects", "rev-parse", "--verify", "--quiet", "--end-of-options", commit+"^{commit}"); err != nil || strings.TrimSpace(string(resolved)) != commit {
		return nil, badCommit
	}
	if len(paths) == 0 {
		return &linkv1.ResolvedObjects{}, nil
	}
	// With -t, a folder is listed also when the call names a path below it.
	output, err := c.gitRead(ctx, append([]string{"--no-replace-objects", "--literal-pathspecs", "ls-tree", "-tz", "--full-tree", commit, "--"}, paths...)...)
	if err != nil {
		return nil, gitFailed()
	}
	entries := map[string]string{}
	for record := range strings.SplitSeq(strings.TrimSuffix(string(output), "\x00"), "\x00") {
		if record == "" {
			continue
		}
		about, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(about)
		if !ok || len(fields) != 3 || !validObjectName(fields[2]) {
			return nil, gitFailed()
		}
		entries[name] = fields[2]
	}
	var files previewFiles
	if request.PreviewDependencies {
		files, err = c.previewFiles(ctx, commit, paths, entries)
		if err != nil {
			return nil, err
		}
	}
	objects := make([]string, len(paths))
	for i, name := range paths {
		objects[i] = files.fingerprint(name, entries)
	}
	matches, err := c.checkDeclarations(ctx, request, objects)
	if err != nil {
		return nil, err
	}
	return &linkv1.ResolvedObjects{Objects: objects, Matches: matches}, nil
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
	return c.readWorkingFile(request)
}

// ReadDesign opens the whole drawing once, with the same path and size checks as ReadFile.
// The 1 MiB limit on network chunks still applies to ReadFile.
func (c *Checkout) ReadDesign(name string) (*FileRead, error) {
	if err := ValidPath(name); err != nil {
		return nil, err
	}
	return c.readWorkingFile(&linkv1.ReadFile{Path: name, Length: MaxDesignFileBytes})
}

func (c *Checkout) readWorkingFile(request *linkv1.ReadFile) (*FileRead, error) {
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
// SHA-256 the page opened. Without a checksum it makes the file, when nothing is at the path.
// The text is UTF-8 of at most 1 MiB. The runner writes a temporary file in the same folder with
// the file's mode, flushes it to disk, and exchanges it with the file.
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
	if len(request.BaseSha256) == 0 {
		// An import can recreate a missing drawing at its registered path. Link the
		// flushed temporary file without replacing a concurrent save.
		if design && (path.Ext(name) != ".fig" || len(text) == 0) {
			return nil, refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadPath)
		}
		if design && name == importpaths.DefaultDrawing {
			if err := c.root.Mkdir(path.Dir(name), 0755); err != nil && !errors.Is(err, fs.ErrExist) {
				return nil, fileError(err)
			}
		}
		if err := c.create(name, text, 0644); err != nil {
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
	if err := c.replace(name, text, info.Mode().Perm(), current); err != nil {
		return nil, err
	}
	written := sha256.Sum256(text)
	return &linkv1.WriteFileReply{Sha256: written[:]}, nil
}

// replace puts data in the place of a file that holds exactly the bytes current. It refuses when another
// program changed the file, and leaves that change alone.
func (c *Checkout) replace(name string, data []byte, mode fs.FileMode, current []byte) error {
	return c.saveFile(name, data, mode, func(temp string) error { return c.exchange(temp, name, data, current) })
}

// create puts data at a name that nothing has.
func (c *Checkout) create(name string, data []byte, mode fs.FileMode) error {
	return c.saveFile(name, data, mode, func(temp string) error {
		err := c.root.Link(temp, name)
		_ = c.root.Remove(temp)
		if errors.Is(err, fs.ErrExist) {
			return refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, detailChanged)
		}
		return fileError(err)
	})
}

// exchange gives the staged file and the file each other's name, and then compares what came out. An
// exchange is no comparison, so an edit that another program saves in between can come out. The rule is that
// only expected bytes and the own ones are deleted: the edit goes back to its place, and when yet another
// one came out instead, that one stays beside the file. A stop at any point leaves it there too.
func (c *Checkout) exchange(staged, name string, data, current []byte) error {
	holds := func(name string, content []byte) bool {
		info, err := c.root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		found, err := c.root.ReadFile(name)
		return err == nil && bytes.Equal(found, content)
	}
	changed := refuse(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, detailChanged)
	folder, err := c.root.Open(cmp.Or(pathParent(name), "."))
	if err != nil {
		_ = c.root.Remove(staged)
		return fileError(err)
	}
	defer folder.Close()
	swap := func(step string) error {
		if c.between != nil {
			c.between(step)
		}
		return exchange(folder, path.Base(staged), path.Base(name))
	}
	switch err := swap("exchange"); {
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.EINVAL):
		// The file system cannot exchange two files. An edit between this comparison and the rename is lost.
		if holds(name, current) {
			err = c.root.Rename(staged, name)
		} else {
			err = changed
		}
		if err != nil {
			_ = c.root.Remove(staged)
		}
		return fileError(err)
	case err != nil:
		_ = c.root.Remove(staged)
		return fileError(err)
	case holds(staged, current):
		return fileError(c.root.Remove(staged))
	}
	if swap("restore") == nil && holds(staged, data) {
		return cmp.Or(fileError(c.root.Remove(staged)), error(changed))
	}
	changed.Kept = path.Base(staged)
	return changed
}

// saveFile writes data into a flushed temporary file beside name, and gives it to place, which uses it up.
func (c *Checkout) saveFile(name string, data []byte, mode fs.FileMode, place func(temp string) error) error {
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
	if err := place(temp); err != nil {
		return err
	}
	c.syncFolder(folder)
	return nil
}

// tempName names the staged file of a save. It can hold an edit of another program after a refused save,
// so the name tells the file that it belongs to, and nothing removes such a file later.
func tempName(name string) string {
	folder, base := pathParent(name), path.Base(name)
	end := ".lgtm-save-" + randomSuffix()
	temp := base[:min(len(base), maxNameBytes-len(end))] + end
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
