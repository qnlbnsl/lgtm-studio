package mockups

import (
	"bytes"
	"context"
	"crypto/sha1" // Git blob identifiers for a SHA-1 repository.
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	frameOwner   = "mockups:"
	readChunk    = 1 << 20
	maxFrameFile = 64 << 20
	// A design file from the editor is any bytes, up to the largest file that a frame reads.
	maxDesignSave = maxFrameFile
)

var errAgentOffline = store.NewDomainError("The machine is not connected.")

func framePage(req *webv1.OpenMockFrameRequest, m *linkv1.RecordMocksRequest) string {
	if id := req.GetScreenId(); id != "" {
		for _, screen := range m.Screens {
			if screen.Id != id {
				continue
			}
			if req.State == nil {
				return screen.Path
			}
			for _, state := range screen.States {
				if state.Name == req.GetState() {
					return state.Path
				}
			}
		}
		return ""
	}
	for _, component := range m.Components {
		if component.Id == req.GetComponentId() {
			return component.DemoPath
		}
	}
	return ""
}

// A team's worktree can disappear as soon as it reports back. All the
// linked worktrees share the local Git objects. Resolve committed preview
// reads through the same machine's attached folder, including old revisions.
// Keep the editor's write target separate.
func previewCheckout(ctx context.Context, q querier, project string, recorded place) (place, error) {
	if project == "" {
		return recorded, nil
	}
	var folder string
	err := q.QueryRow(ctx, `SELECT f.resolved_path FROM projects p JOIN repository_folders f
 ON f.id=p.folder_id AND f.repository_id=p.repository_id AND f.machine_id=p.machine_id
 WHERE p.id=$1 AND p.machine_id=$2 AND NOT p.deleted AND NOT p.archived`, project, recorded.machine).Scan(&folder)
	if errors.Is(err, pgx.ErrNoRows) {
		return recorded, nil
	}
	if err != nil {
		return place{}, err
	}
	recorded.checkout = folder
	return recorded, nil
}

func (s *Service) OpenMockFrame(ctx context.Context, req *connect.Request[webv1.OpenMockFrameRequest]) (*connect.Response[webv1.OpenMockFrameResponse], error) {
	t, err := newTarget(req.Msg.GetProjectId(), req.Msg.GetRepositoryId())
	if err != nil {
		return nil, publicError(err)
	}
	screen, component := req.Msg.GetScreenId(), req.Msg.GetComponentId()
	if (screen == "") == (component == "") || (screen != "" && !screenID.MatchString(screen)) ||
		(component != "" && (!validID(component) || req.Msg.State != nil || req.Msg.Rev != nil)) ||
		(req.Msg.Rev != nil && req.Msg.GetRev() == 0) {
		return nil, publicError(errInvalid)
	}
	var m mockRevision
	err = s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if _, err := resolveTarget(ctx, tx, t, false); err != nil {
			return err
		}
		var err error
		m, err = selectMock(ctx, tx, t.key(), screen, req.Msg.GetRev())
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		m.place, err = previewCheckout(ctx, tx, t.projectID, m.place)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	entry := framePage(req.Msg, m.record)
	if entry == "" {
		return nil, publicError(errNotFound)
	}
	handler, suffix := s.previewPage(entry, m, nil)
	// The mockup's sandbox gives its page no origin, so its relative assets carry the key in their path.
	frame, err := s.openPage(ctx, t, handler, m.place, m.record.Commit, entry, suffix)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.OpenMockFrameResponse{Frame: frame}), nil
}

// The files of the page are read once and kept. An inspection always reads the
// page itself from the machine, which checks the access again before any kept
// file is used.
func (s *Service) previewPage(entry string, m mockRevision, inputs *previewInputs) (http.Handler, string) {
	page, suffix := mockPage(entry, func(ctx context.Context, name string) ([]byte, error) {
		read := s.readSaved
		if inputs != nil && name == entry {
			read = s.readCommitted
		}
		// A runner reconnect can interrupt a file transfer. Retry only this
		// immutable asset once, never the browser actions or a working file.
		data, err := read(ctx, m.place, m.record.Commit, name)
		if inputs != nil && m.reviewing {
			if err != nil {
				inputs.fail()
			} else {
				inputs.add(name, data)
			}
		}
		if connect.CodeOf(err) != connect.CodeUnavailable {
			return data, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
			return read(ctx, m.place, m.record.Commit, name)
		}
	})
	if inputs != nil && m.reviewing {
		inputs.page, inputs.entry, inputs.commit = page, entry, m.record.Commit
		return inputs, suffix
	}
	return page, suffix
}

// One isolated review can request assets concurrently, including imports
// triggered only after a click. Capture the raw bytes before compression or
// HTML injection. The record stores only repository paths and Git blob IDs.
type previewInputs struct {
	page          http.Handler
	entry, commit string
	mu            sync.Mutex
	files         map[string]string
	catalogName   string
	catalogData   []byte
	catalogSeen   bool
	trace         messageReads
	active        int
	failed        bool
}

func (p *previewInputs) fail() {
	p.mu.Lock()
	p.failed = true
	p.mu.Unlock()
}

func previewBlob(commit string, data []byte) string {
	sum := sha256.New()
	if len(commit) == 40 {
		sum = sha1.New()
	}
	fmt.Fprintf(sum, "blob %d\x00", len(data))
	sum.Write(data)
	return hex.EncodeToString(sum.Sum(nil))
}

func (p *previewInputs) add(name string, data []byte) {
	id := previewBlob(p.commit, data)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files == nil {
		p.files = map[string]string{}
	}
	if old, ok := p.files[name]; ok && old != id || !ok && len(p.files) >= 256 {
		p.failed = true
		return
	}
	p.files[name] = id
	if strings.HasSuffix(name, ".messages.mjs") {
		if p.catalogSeen || len(data) > 1<<20 {
			p.catalogName, p.catalogData = "", nil
		} else {
			p.catalogName, p.catalogData = name, data
		}
		p.catalogSeen = true
	}
}

func (p *previewInputs) snapshot() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failed || p.active != 0 || !validCommit(p.commit) || p.files[p.entry] == "" {
		return nil
	}
	if projected := p.projectedInputs(); projected != nil {
		return projected
	}
	data, err := json.Marshal(p.files)
	if err != nil || len(data) > 64<<10 {
		return nil
	}
	return data
}

func (p *previewInputs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.active++
	p.mu.Unlock()
	result := reviewResponse{ResponseWriter: w}
	p.page.ServeHTTP(&result, r)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.active--
	if result.status != http.StatusOK || r.Context().Err() != nil || r.Method != http.MethodGet {
		p.failed = true
	}
}

// A browser must request each asset again for the next inspection. The
// immutable server cache is still safe because each read passes through add.
type reviewResponse struct {
	http.ResponseWriter
	status int
}

func (w *reviewResponse) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *reviewResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(data)
	if err != nil || n != len(data) {
		w.status = http.StatusBadGateway
	}
	return n, err
}

// openPage opens a frame of a recorded page. The pages of one folder at one
// commit share an address, so the browser fetches the files that they share
// once. The address names the page's file. The suffix is part of what they share,
// because a flow and a preview of one page serve its folder at different paths.
func (s *Service) openPage(ctx context.Context, t target, handler http.Handler, p place, commit, entry, suffix string) (*webv1.MockupFrame, error) {
	spec := display.Spec{Kind: display.KindPage, Owner: frameOwner + t.key(), Handler: handler, KeyInPath: true}
	if fullCommit(commit) {
		spec.Share = strings.Join([]string{t.key(), p.machine, p.checkout, commit, path.Dir(entry), suffix}, "\x00")
	}
	frame, err := s.openFrame(ctx, spec, nil)
	if err != nil {
		return nil, err
	}
	if fullCommit(commit) {
		// The browser asks for the page as soon as it has the address, so its read starts now.
		go func(ctx context.Context) { _, _ = s.readSaved(ctx, p, commit, entry) }(context.WithoutCancel(ctx))
	}
	frame.Url += suffix + url.PathEscape(path.Base(entry))
	return frame, nil
}

func (s *Service) openFrame(ctx context.Context, spec display.Spec, renewEditor *string) (*webv1.MockupFrame, error) {
	if s.options.Display == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server has no display ports."))
	}
	var f display.Frame
	if renewEditor != nil {
		var ok bool
		f, ok = s.options.Display.RenewEditor(ctx, *renewEditor, spec.Owner)
		if !ok {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("The editor frame has ended."))
		}
	} else {
		var err error
		f, err = s.options.Display.Open(ctx, spec)
		if err != nil {
			return nil, publicError(err)
		}
	}
	return &webv1.MockupFrame{Id: f.ID, Url: f.URL, RelayPath: f.RelayPath, ExpiresAt: timestamppb.New(f.ExpiresAt)}, nil
}

func (s *Service) ReleaseMockFrame(ctx context.Context, req *connect.Request[webv1.ReleaseMockFrameRequest]) (*connect.Response[webv1.ReleaseMockFrameResponse], error) {
	id := req.Msg.GetId()
	if !validID(id) {
		return nil, publicError(errInvalid)
	}
	if s.options.Display != nil {
		if owner, ok := s.options.Display.Owner(id); ok && strings.HasPrefix(owner, frameOwner) {
			s.options.Display.ReleasePage(ctx, id)
		}
	}
	return connect.NewResponse(&webv1.ReleaseMockFrameResponse{}), nil
}

func (s *Service) readCommitted(ctx context.Context, p place, commit, name string) ([]byte, error) {
	return s.readDesignBytes(ctx, p, &commit, name)
}

func (s *Service) readDesignBytes(ctx context.Context, p place, commit *string, name string) ([]byte, error) {
	if !validPath(name) {
		return nil, publicError(errNotFound)
	}
	var data []byte
	for {
		result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{
			Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{
				Path: name, Commit: commit, Offset: uint64(len(data)), Length: readChunk,
			}},
		}, Download: readChunk})
		if err != nil {
			return nil, err
		}
		if failure := result.Reply.GetError(); failure != nil {
			switch failure.GetKind() {
			case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE:
				return nil, publicError(errNotFound)
			case linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE:
				return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("The file is larger than 64 MiB."))
			default:
				return nil, publicError(errMachineReply)
			}
		}
		info := result.Reply.GetReadFile()
		if info == nil || result.EndError != nil {
			return nil, publicError(errMachineReply)
		}
		if info.Size > maxFrameFile || len(data)+len(result.Data) > maxFrameFile {
			return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("The file is larger than 64 MiB."))
		}
		data = append(data, result.Data...)
		if uint64(len(data)) == info.Size {
			if commit == nil {
				digest := sha256.Sum256(data)
				if !bytes.Equal(digest[:], info.GetSha256()) {
					return nil, publicError(errChanged)
				}
			}
			return data, nil
		}
		if len(result.Data) != readChunk || uint64(len(data)) > info.Size {
			return nil, publicError(errMachineReply)
		}
	}
}

func (s *Service) OpenDesignEditor(ctx context.Context, req *connect.Request[webv1.OpenDesignEditorRequest]) (*connect.Response[webv1.OpenDesignEditorResponse], error) {
	t, err := newTarget(req.Msg.GetProjectId(), req.Msg.GetRepositoryId())
	if err != nil {
		return nil, publicError(err)
	}
	if req.Msg.RenewFrameId != nil && !validID(req.Msg.GetRenewFrameId()) {
		return nil, publicError(errInvalid)
	}
	upstream, err := url.Parse(s.options.EditorURL)
	if err != nil || upstream.Host == "" || upstream.User != nil || (upstream.Scheme != "http" && upstream.Scheme != "https") {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The design editor is not available."))
	}
	var file editorFile
	err = s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		file, err = resolveEditorFile(ctx, tx, t)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	filePath := "/files/" + path.Base(file.name)
	spec := display.Spec{Kind: display.KindEditor, Owner: file.owner(t)}
	if req.Msg.RenewFrameId == nil {
		spec.Handler = display.EditorPage(upstream, filePath, s.editorFile(t, file))
	}
	frame, err := s.openFrame(ctx, spec, req.Msg.RenewFrameId)
	if err != nil {
		return nil, err
	}
	address, err := url.Parse(frame.Url)
	if err != nil {
		s.options.Display.Release(frame.Id)
		return nil, publicError(err)
	}
	query := address.Query()
	fileURL := url.URL{Scheme: address.Scheme, Host: address.Host, Path: filePath, RawQuery: address.RawQuery}
	query.Set("file", fileURL.String())
	address.RawQuery = query.Encode()
	frame.Url = address.String()
	return connect.NewResponse(&webv1.OpenDesignEditorResponse{Frame: frame}), nil
}

// A project edits the checkout that recorded its newest mockups. A repository
// edits its agent's checkout unless only the committed revision is available.
func resolveEditorFile(ctx context.Context, tx *store.ReadTx, t target) (editorFile, error) {
	var file editorFile
	if _, err := resolveTarget(ctx, tx, t, false); err != nil {
		return file, err
	}
	if t.projectID != "" {
		m, err := selectMock(ctx, tx, t.key(), "", 0)
		if err != nil {
			return file, err
		}
		if m.record.GetDesignFile() == "" {
			return file, errNoDesign
		}
		file = editorFile{name: m.record.DesignFile, commit: m.record.Commit, read: m.place, writer: m.place}
	} else {
		design, err := selectDesign(ctx, tx, t.repositoryID)
		if err != nil {
			return file, err
		}
		file = editorFile{name: design.record.File, commit: design.record.Commit, read: design.place}
		if !design.kept {
			file.writer, err = repositoryAgent(ctx, tx, t.repositoryID)
			if err != nil && !errors.Is(err, errNoAgent) {
				return file, err
			}
		}
	}
	switch strings.ToLower(path.Ext(file.name)) {
	case ".fig", ".pen":
		return file, nil
	default:
		return file, connect.NewError(connect.CodeFailedPrecondition, errors.New("OpenPencil opens .fig and .pen files."))
	}
}

// editorFile is the design file of an editor frame: where it is read, and where a save goes.
type editorFile struct {
	name, commit string
	read         place
	writer       place
}

// The handler keeps its original file binding. A new checkout, a change
// of write access or a different committed drawing needs a fresh frame.
func (file editorFile) owner(t target) string {
	p := file.writer
	binding := []string{t.key(), file.name, p.machine, p.checkout, p.agent}
	if p.checkout == "" {
		binding = append(binding, file.read.machine, file.read.checkout, file.read.agent, file.commit)
	}
	return frameOwner + strings.Join(binding, "\x00")
}

func (s *Service) readEditorFile(ctx context.Context, file editorFile) ([]byte, error) {
	if file.writer.checkout == "" {
		return s.readCommitted(ctx, file.read, file.commit, file.name)
	}
	return s.readDesignBytes(ctx, file.writer, nil, file.name)
}

func (s *Service) editorFile(t target, file editorFile) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Committed revisions have no writable checkout. Tell the editor
		// before the owner edits and reject saves without reading the body.
		if file.writer.checkout == "" {
			w.Header().Set("Lgtm-Design-Read-Only", "1")
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			data, err := s.readEditorFile(r.Context(), file)
			if err != nil {
				if connect.CodeOf(err) == connect.CodeNotFound {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			digest := sha256.Sum256(data)
			w.Header().Set("ETag", designETag(digest[:]))
			w.Header().Set("Lgtm-Design-File", "1")
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			if r.Method == http.MethodGet {
				_, _ = w.Write(data)
			}
		case http.MethodPut:
			keys := r.Header.Values(store.RequestKeyHeader)
			if len(keys) != 1 || keys[0] == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if display.Relayed(r) && (len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") == "") {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "http" && u.Scheme != "https") {
					w.WriteHeader(http.StatusForbidden)
					return
				}
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDesignSave))
			if err != nil {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			base := parseDesignETag(r.Header.Get("If-Match"))
			if base == nil {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			digest, status := s.saveEditorFile(r.Context(), r.Header, t, file.writer, file.name, base, body)
			if status == http.StatusNoContent {
				w.Header().Set("ETag", designETag(digest))
			}
			w.WriteHeader(status)
		default:
			w.Header().Set("Allow", "GET, HEAD, PUT")
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func designETag(digest []byte) string { return `"` + hex.EncodeToString(digest) + `"` }

func parseDesignETag(tag string) []byte {
	if len(tag) != hex.EncodedLen(sha256.Size)+2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return nil
	}
	digest, err := hex.DecodeString(tag[1 : len(tag)-1])
	if err != nil || tag != designETag(digest) {
		return nil
	}
	return digest
}

func (s *Service) saveEditorFile(ctx context.Context, header http.Header, t target,
	p place, name string, base, content []byte) ([]byte, int) {
	if p.checkout == "" {
		return nil, http.StatusBadGateway
	}
	// The receipt binds the save key to the checkout, the original content and the new digest.
	contentHash := sha256.Sum256(content)
	fingerprint := []byte(t.key() + "\x00" + p.machine + "\x00" + p.checkout + "\x00" + name + "\x00")
	fingerprint = append(fingerprint, base...)
	fingerprint = append(fingerprint, contentHash[:]...)
	const saveProcedure = "/lgtm.v1.MockupService/SaveEditorFile"
	id, err := machinecalls.NewReceipts(s.options.Store).CallID(ctx, header, saveProcedure, wrapperspb.Bytes(fingerprint))
	switch connect.CodeOf(err) {
	case connect.CodeInvalidArgument:
		return nil, http.StatusBadRequest
	case connect.CodeAlreadyExists:
		return nil, http.StatusConflict
	}
	if err != nil {
		return nil, http.StatusBadGateway
	}
	digest, status := s.writeDesignBytes(ctx, p, id, name, base, content)
	if status != http.StatusNoContent {
		return nil, status
	}
	_, err = s.options.Store.WriteOnce(ctx, store.Request{
		Key: id, Caller: "editor notice", Procedure: saveProcedure, ReceiptSafe: true,
		FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: fingerprint},
	}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if _, err := s.options.Held(ctx, tx, p.machine); err != nil {
			return nil, err
		}
		if err := s.options.Agents.SendNotice(ctx, tx, p.machine, p.agent, p.agent, "The owner changed "+name+"."); err != nil {
			return nil, err
		}
		return nil, publishDesignSave(tx, t)
	})
	if err != nil {
		return nil, http.StatusBadGateway
	}
	return digest, http.StatusNoContent
}

// The frame and drawing jobs acquire the upload slot at the write.
// OpenPencil acquires it before its final permission check.
func (s *Service) writeDesignBytes(ctx context.Context, p place, id, name string, base, content []byte) ([]byte, int) {
	unlock, err := s.lockUpload(ctx, p, name)
	if err != nil {
		return nil, http.StatusBadGateway
	}
	defer unlock()
	return s.uploadDesign(ctx, p, id, name, base, content)
}

// The caller owns the upload slot and has checked the current permission.
func (s *Service) uploadDesign(ctx context.Context, p place, id, name string, base, content []byte) ([]byte, int) {
	if ctx.Err() != nil {
		return nil, http.StatusBadGateway
	}
	result, err := s.call(ctx, p, machinecalls.Request{
		Call: &linkv1.MachineCall{CallId: id, Changes: true, Kind: &linkv1.MachineCall_WriteFile{WriteFile: &linkv1.WriteFile{
			Path: name, BaseSha256: base, Size: uint64(len(content)), DesignFile: true,
		}}},
		Upload: content,
	})
	expected := sha256.Sum256(content)
	return designSaveResult(result, err, result.Reply.GetWriteFile().GetSha256(), expected[:])
}

func designSaveResult(result machinecalls.Result, err error, digest, expected []byte) ([]byte, int) {
	if err != nil {
		return nil, http.StatusBadGateway
	}
	switch result.Reply.GetError().GetKind() {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED:
		return nil, http.StatusPreconditionFailed
	case linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY:
		return nil, http.StatusForbidden
	}
	if result.EndError != nil || len(digest) != sha256.Size || !bytes.Equal(digest, expected) {
		return nil, http.StatusBadGateway
	}
	return digest, http.StatusNoContent
}

func publishDesignSave(tx *store.Tx, t target) error {
	if t.projectID != "" {
		return nil
	}
	return tx.RecordOnce(store.ChangeRef{Topic: designTopic, Scope: t.key(), Key: t.key(), Change: store.Saved})
}

// A recorded design may share styles between sibling screens. Give the
// browser a nested URL so ../ keeps the frame key. Leave individual pages
// rooted in their own directory. Legacy folders share only styles.
// Structured screen and component bundles have a separate asset allowlist.
func mockPage(entry string, read func(context.Context, string) ([]byte, error)) (http.Handler, string) {
	frame := importpaths.FrameFor(entry)
	local := display.CommitPage(entry, read)
	if frame.Mount != "" {
		local = http.StripPrefix("/"+strings.TrimSuffix(frame.Mount, "/"), local)
	}
	shared := display.CommitPage(path.Join(frame.Root, "index.html"), read)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		switch {
		case strings.HasPrefix(name, frame.Mount):
			if name != frame.Mount && strings.HasSuffix(name, "/") {
				r = r.Clone(r.Context())
				r.URL.Path += "index.html"
			}
			local.ServeHTTP(w, r)
		case frame.Shared(name):
			shared.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	}), frame.Mount
}
