package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
)

// Folder add-ons are machine-local packages. They have no checkout, and the
// server can ask for a reviewed template or a manifest, never arbitrary files.
func (s *Server) addonFolder(c *call, call *linkv1.MachineCall) {
	req := call.GetAddonFolder()
	create := req.GetTemplateKind() != ""
	if call.GetCheckoutPath() != "" || call.GetChanges() != create || create != (req.GetName() != "") {
		_ = c.session.send(replyError(c.id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall))
		return
	}
	if !create {
		head, data := s.addonManifest(c.ctx, c.id, req)
		if c.session.send(head) == nil && data != nil {
			c.finishBytes(0, data)
		}
		return
	}
	// As for a checkout edit, a reconnect during creation must not run the
	// write twice. Save the small starter manifest until the receipt expires.
	entry, first := s.receipts.begin("addon:" + c.id)
	if first {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), changeLimit)
		defer cancel()
		head, data := s.addonManifest(ctx, c.id, req)
		entry.download = data
		s.receipts.finish(entry, []*linkv1.ServeRequest{head})
	}
	s.repeat(c, entry)
}

func (s *Server) addonManifest(ctx context.Context, id string, req *linkv1.AddonFolder) (*linkv1.ServeRequest, []byte) {
	path := addonPath(req.GetFolder(), s.opts.Locator.StateDir)
	if path == "" {
		return replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE, "Choose an absolute add-on folder outside Studio's private data."), nil
	}
	var data []byte
	var err error
	switch req.GetTemplateKind() {
	case "":
		data, err = addonpkg.LoadFolderBytes(ctx, path)
	case "widget", "dashboard":
		data, err = addonpkg.CreateTemplateBytes(ctx, path, req.GetTemplateKind(), req.GetName())
	default:
		return replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported), nil
	}
	switch {
	case errors.Is(err, fs.ErrExist):
		return replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, "The add-on destination already exists."), nil
	case errors.Is(err, fs.ErrNotExist):
		return replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The add-on folder or its manifest could not be found."), nil
	case err != nil || len(data) == 0 || len(data) > addonpkg.MaxManifest:
		return replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The add-on package could not be checked."), nil
	case !s.safeManifest(data):
		return replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailScreen), nil
	}
	return reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_AddonFolder{
		AddonFolder: &linkv1.AddonFolderReply{Size: uint64(len(data))},
	}}), data
}

// Check both the file and decoded JSON strings, including escaped credentials.
// Masking a manifest would silently change the package the owner approved.
func (s *Server) safeManifest(data []byte) bool {
	var text bytes.Buffer
	text.Write(data)
	decoder := json.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
		if value, ok := tok.(string); ok {
			text.WriteByte(0)
			text.WriteString(value)
		}
	}
	masked, err := s.screen(text.Bytes())
	return err == nil && bytes.Equal(masked, text.Bytes())
}

func addonPath(folder, state string) string {
	if folder == "" || len(folder) > 4096 || !utf8.ValidString(folder) || strings.ContainsAny(folder, "\x00\r\n") {
		return ""
	}
	path := filepath.FromSlash(folder)
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		if part == ".." || part == "." {
			return ""
		}
	}
	home, _ := os.UserHomeDir()
	if strings.HasPrefix(folder, "~/") {
		if !filepath.IsAbs(home) {
			return ""
		}
		path = filepath.Join(home, path[2:])
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || path == filepath.Dir(path) || strings.EqualFold(path, home) {
		return ""
	}
	if state != "" {
		// Resolve parent aliases before comparing against the private data
		// directory. The leaf may be new and the package loader rejects links.
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return ""
		}
		path = filepath.Join(parent, filepath.Base(path))
		base, err := filepath.EvalSymlinks(state)
		if err != nil {
			return ""
		}
		if rel, err := filepath.Rel(strings.ToLower(base), strings.ToLower(path)); err == nil && filepath.IsLocal(rel) {
			return ""
		}
	}
	return path
}
