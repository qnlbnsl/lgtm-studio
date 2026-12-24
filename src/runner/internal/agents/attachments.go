package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/labels"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Files and images of a message, stage 2, part 8 (docs/specs/2026-12-02-conversation-extras-design.md).
// The runner fetches each file of a Prompt or a Steer from the server before it hands the command
// to the keeper, and writes it into a folder of the message outside every worktree:
// <runner state folder>/attachments/<agent>/<item>/<n><extension>. The keeper checks each file again
// before it writes the prompt. The agent reads the folder as an additional directory of its session.

const (
	// attachmentsFolderName is the folder of the state folder that holds every agent's files.
	attachmentsFolderName = "attachments"
	// attachmentCountLimit, attachmentFileLimit and attachmentMessageLimit are the limits of one
	// message: 10 files of at most 100 MiB, and 200 MiB together.
	attachmentCountLimit   = 10
	attachmentFileLimit    = 100 << 20
	attachmentMessageLimit = 200 << 20
	// attachmentPartLimit is the largest part that ReadAttachment returns.
	attachmentPartLimit = 1 << 20
	// attachmentImageBlockLimit is the largest picture that the model receives as an image. A larger
	// picture goes only as a file.
	attachmentImageBlockLimit = 5 << 20
	// attachmentNameLimit and attachmentTypeLimit bound the display name and the media type.
	attachmentNameLimit = 255
	attachmentTypeLimit = 128
	// attachmentSniffBytes is how much of a file the type is found from.
	attachmentSniffBytes = 512
	// attachmentKeep is how long an agent's folder lives after its newest file was written.
	attachmentKeep = 30 * 24 * time.Hour
	// attachmentHEIC is the stored type of a HEIC photo, which the server does not decode.
	attachmentHEIC = "image/heic"
)

// errAttachmentMismatch says that a file of a message does not match its record: its size, its
// SHA-256 digest or its type. A message with such a file never reaches the agent.
var errAttachmentMismatch = errors.New("An attached file does not match its message.")

// errAttachmentFolder says that the folder of a message's files could not be made private.
var errAttachmentFolder = errors.New("The folder of the attached files could not be prepared.")

// AttachmentsRoot returns the folder of every agent's attached files in a runner state folder.
func AttachmentsRoot(stateDir string) string {
	return filepath.Join(stateDir, attachmentsFolderName)
}

// AttachmentReader reads one part of an attachment from the server: the bytes from offset, at most
// 1 MiB, and the whole size. The link's LinkService.ReadAttachment is the reader of the runner.
type AttachmentReader func(ctx context.Context, attachmentID string, offset uint64) ([]byte, uint64, error)

// messageFiles are the files of one message in the folder of that message.
type messageFiles struct {
	dir  string
	list []*linkv1.MessageAttachment
}

// attachmentsRoot is the folder of every agent's files. A keeper's agent supervisor gets its runner's folder
// through the handoff, because its own state folder is the keeper's.
func (r *Runner) attachmentsRoot() string {
	if r.opts.attachmentsRoot != "" {
		return r.opts.attachmentsRoot
	}
	return AttachmentsRoot(r.opts.StateDir)
}

// messageFilesOf returns the files of a message of agent whose item is item, or nil for a message
// without files.
func (r *Runner) messageFilesOf(agent string, item uint64, list []*linkv1.MessageAttachment) *messageFiles {
	if len(list) == 0 {
		return nil
	}
	return &messageFiles{dir: filepath.Join(r.attachmentsRoot(), agent, strconv.FormatUint(item, 10)), list: list}
}

// agentAttachments makes the agent's folder of files, private to the user, and returns its path.
// It is the additional directory of every session of the agent. It returns "" when the folder
// cannot be made; the agent then cannot read its files, and a message's prompt still names them.
func (r *Runner) agentAttachments(agent string) string {
	dir, err := privateAttachmentFolders(r.attachmentsRoot(), agent)
	if err != nil {
		if r.opts.Logger != nil {
			r.opts.Logger.Warn("attachments_folder_failed", "message", errAttachmentFolder.Error())
		}
		return ""
	}
	return dir
}

// validMessageFiles checks the files of a message as the link does: at most 10, each with a
// canonical identifier, a display name, a type, a kind, a size of at most 100 MiB and a SHA-256, at
// most 200 MiB together, and no file twice.
func validMessageFiles(list []*linkv1.MessageAttachment) bool {
	if len(list) > attachmentCountLimit {
		return false
	}
	var total uint64
	seen := make(map[string]bool, len(list))
	for _, file := range list {
		if file == nil || !acpIdentifier(file.GetAttachmentId(), 64) || seen[file.GetAttachmentId()] ||
			!validAttachmentName(file.GetName()) || !validAttachmentType(file.GetMediaType()) ||
			file.GetSize() == 0 || file.GetSize() > attachmentFileLimit || len(file.GetSha256()) != sha256.Size {
			return false
		}
		switch file.GetKind() {
		case linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE:
		default:
			return false
		}
		seen[file.GetAttachmentId()] = true
		total += file.GetSize()
	}
	return total <= attachmentMessageLimit
}

// validAttachmentName accepts the server's masked display name: 1 to 255 bytes of UTF-8 without a
// slash, a backslash or a control character. It is display text and never a path.
func validAttachmentName(name string) bool {
	if name == "" || len(name) > attachmentNameLimit || labels.PrivateEnvironmentName(name) || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r == '/' || r == '\\' || r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 {
			return false
		}
	}
	return true
}

// validAttachmentType accepts 1 to 128 bytes of printable ASCII.
func validAttachmentType(mediaType string) bool {
	if mediaType == "" || len(mediaType) > attachmentTypeLimit {
		return false
	}
	for i := range len(mediaType) {
		if mediaType[i] < 0x20 || mediaType[i] > 0x7e {
			return false
		}
	}
	return true
}

// sniffAttachmentType finds a file's type from its first 512 bytes by the server's rule: a HEIC
// photo by its brand, and every other file by net/http.DetectContentType, without parameters, as
// the server stores it ("text/plain; charset=utf-8" is "text/plain").
func sniffAttachmentType(head []byte) string {
	if len(head) >= 12 {
		switch string(head[4:12]) {
		case "ftypheic", "ftypheix", "ftyphevc", "ftypmif1":
			return attachmentHEIC
		}
	}
	mediaType, _, _ := strings.Cut(http.DetectContentType(head), ";")
	return strings.TrimSpace(mediaType)
}

// attachmentImageType reports whether a type is one of the four raster types of a picture.
func attachmentImageType(mediaType string) bool {
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// attachmentExtension returns the extension of a file of the stored type.
func attachmentExtension(mediaType string) string {
	base, _, _ := strings.Cut(mediaType, ";")
	switch strings.TrimSpace(base) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	default:
		return ".bin"
	}
}

// attachmentPath returns the path of the n-th file of a message, counted from 1.
func attachmentPath(dir string, n int, file *linkv1.MessageAttachment) string {
	return filepath.Join(dir, strconv.Itoa(n)+attachmentExtension(file.GetMediaType()))
}

// privateAttachmentFolders makes the folder of every agent's files and the agent's folder in it,
// each with the mode 0700, and returns the agent's folder.
func privateAttachmentFolders(root, agent string) (string, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || !harnessHomeAgent(agent) {
		return "", errAttachmentFolder
	}
	if _, err := privateHarnessFolder(root); err != nil {
		return "", errAttachmentFolder
	}
	dir, err := privateHarnessFolder(filepath.Join(root, agent))
	if err != nil {
		return "", errAttachmentFolder
	}
	return dir, nil
}

// FetchMessageFiles writes every file of a message of agent, whose thread item is item, into the
// message's folder under root, and checks each again: its size and its SHA-256 must match the
// message, and its type, found from its bytes by the server's rule, must match the stored type. A
// file that is already there and matches is not fetched again, so a restart of the runner fetches
// only a file that is missing or that does not match. A file that does not match is never left in
// the folder. Each file is written to a temporary file of the folder and renamed into place.
// After verification, the runner tries to make a JPEG copy of each HEIC photo.
func FetchMessageFiles(ctx context.Context, root, agent string, item uint64, list []*linkv1.MessageAttachment, read AttachmentReader) error {
	if item == 0 || read == nil || !validMessageFiles(list) {
		return errAttachmentMismatch
	}
	agentDir, err := privateAttachmentFolders(root, agent)
	if err != nil {
		return err
	}
	dir, err := privateHarnessFolder(filepath.Join(agentDir, strconv.FormatUint(item, 10)))
	if err != nil {
		return errAttachmentFolder
	}
	for i, file := range list {
		path := attachmentPath(dir, i+1, file)
		if _, err := checkAttachmentFile(path, file, false); err == nil {
			continue
		}
		if err := fetchAttachment(ctx, dir, path, file, read); err != nil {
			return err
		}
	}
	for i, file := range list {
		if file.GetMediaType() == attachmentHEIC {
			convertAttachmentHEIC(ctx, attachmentPath(dir, i+1, file))
		}
	}
	return nil
}

// fetchAttachment reads one file from the server into a temporary file of dir, checks it, and
// renames it to path.
func fetchAttachment(ctx context.Context, dir, path string, file *linkv1.MessageAttachment, read AttachmentReader) (err error) {
	temporary, err := os.CreateTemp(dir, ".fetch-*")
	if err != nil {
		return errAttachmentFolder
	}
	defer func() {
		if temporary != nil {
			_ = temporary.Close()
			_ = os.Remove(temporary.Name())
		}
	}()
	digest := sha256.New()
	head := make([]byte, 0, attachmentSniffBytes)
	size := file.GetSize()
	for offset := uint64(0); offset < size; {
		data, whole, err := read(ctx, file.GetAttachmentId(), offset)
		if err != nil {
			return err
		}
		if whole != size || len(data) == 0 || len(data) > attachmentPartLimit || uint64(len(data)) > size-offset {
			return errAttachmentMismatch
		}
		if _, err := temporary.Write(data); err != nil {
			return errAttachmentFolder
		}
		digest.Write(data)
		if room := attachmentSniffBytes - len(head); room > 0 {
			head = append(head, data[:min(room, len(data))]...)
		}
		offset += uint64(len(data))
	}
	if !bytes.Equal(digest.Sum(nil), file.GetSha256()) || !attachmentTypeMatches(head, file) {
		return errAttachmentMismatch
	}
	if temporary.Chmod(0o600) != nil || temporary.Sync() != nil {
		return errAttachmentFolder
	}
	if err := temporary.Close(); err != nil {
		return errAttachmentFolder
	}
	name := temporary.Name()
	temporary = nil
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return errAttachmentFolder
	}
	return nil
}

// attachmentTypeMatches applies the server's rule to the first bytes of a file: the sniffed type is
// the stored type, and the four raster types, and only they, make a picture.
func attachmentTypeMatches(head []byte, file *linkv1.MessageAttachment) bool {
	sniffed := sniffAttachmentType(head)
	image := file.GetKind() == linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE
	return sniffed == file.GetMediaType() && image == attachmentImageType(sniffed)
}

// checkAttachmentFile checks a written file against its record: a regular file, not a link, of the
// message's size, digest and type. With keep it returns the file's bytes.
func checkAttachmentFile(path string, file *linkv1.MessageAttachment, keep bool) ([]byte, error) {
	f, err := platform.Open(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, errAttachmentMismatch
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || uint64(info.Size()) != file.GetSize() {
		return nil, errAttachmentMismatch
	}
	digest := sha256.New()
	var kept bytes.Buffer
	writers := []io.Writer{digest}
	if keep {
		kept.Grow(int(file.GetSize()))
		writers = append(writers, &kept)
	}
	head := make([]byte, attachmentSniffBytes)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, errAttachmentMismatch
	}
	head = head[:n]
	out := io.MultiWriter(writers...)
	_, _ = out.Write(head)
	copied, err := io.Copy(out, io.LimitReader(f, int64(file.GetSize())))
	if err != nil || uint64(n)+uint64(copied) != file.GetSize() ||
		!bytes.Equal(digest.Sum(nil), file.GetSha256()) || !attachmentTypeMatches(head, file) {
		return nil, errAttachmentMismatch
	}
	return kept.Bytes(), nil
}

// promptBlocks makes the blocks of a message: the owner's text when it is not blank, then one fixed
// text block that lists every file with its number, display name, size, type and path, then one
// image block for each picture of at most 5 MiB. It checks the size and the digest of every file
// first, so a file that changed after its fetch never reaches the agent.
func promptBlocks(text string, files *messageFiles) ([]map[string]string, error) {
	if files == nil || len(files.list) == 0 {
		return []map[string]string{{"type": "text", "text": text}}, nil
	}
	if !validMessageFiles(files.list) {
		return nil, errAttachmentMismatch
	}
	var blocks, images []map[string]string
	if strings.TrimSpace(text) != "" {
		blocks = append(blocks, map[string]string{"type": "text", "text": text})
	}
	var listing strings.Builder
	listing.WriteString("The owner attached these files to the message. They are in a folder outside your worktree.\n")
	for i, file := range files.list {
		path := attachmentPath(files.dir, i+1, file)
		size, mediaType := file.GetSize(), file.GetMediaType()
		picture := file.GetKind() == linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE && size <= attachmentImageBlockLimit
		data, err := checkAttachmentFile(path, file, picture)
		if err != nil {
			return nil, err
		}
		if mediaType == attachmentHEIC {
			jpegPath := heicJPEGPath(path)
			if jpegSize, jpegData, ok := readConvertedHEIC(jpegPath); ok {
				path, size, mediaType, data = jpegPath, jpegSize, attachmentJPEG, jpegData
				picture = jpegData != nil
			}
		}
		fmt.Fprintf(&listing, "%d. %s, %d bytes, %s: %s", i+1, file.GetName(), size, mediaType, path)
		if picture {
			images = append(images, map[string]string{
				"type": "image", "mimeType": mediaType, "data": base64.StdEncoding.EncodeToString(data),
			})
		} else if attachmentImageType(mediaType) || mediaType == attachmentHEIC {
			listing.WriteString(" (sent as a file)")
		}
		listing.WriteString("\n")
	}
	blocks = append(blocks, map[string]string{"type": "text", "text": listing.String()})
	return append(blocks, images...), nil
}

// SweepAttachments removes the folder of every agent whose newest file was written more than 30 days
// before now. The runner runs it when it starts. A missing folder of attachments is not an error.
func SweepAttachments(root string, now time.Time) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed error
	for _, entry := range entries {
		if !entry.IsDir() || !harnessHomeAgent(entry.Name()) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		newest, err := newestWrite(dir)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		if now.Sub(newest) > attachmentKeep {
			failed = errors.Join(failed, os.RemoveAll(dir))
		}
	}
	return failed
}

// newestWrite returns the latest modification time of the files under dir, or the folder's own time
// when it holds no file.
func newestWrite(dir string) (time.Time, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return time.Time{}, err
	}
	newest, found := info.ModTime(), false
	err = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !found || info.ModTime().After(newest) {
				newest, found = info.ModTime(), true
			}
		}
		return nil
	})
	return newest, err
}
