package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const pencilResultLimit = 48 << 10

var (
	pencilToolName       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	errEditorWait        = errors.New("The call timed out waiting for a free OpenPencil slot. The editor did not run it.")
	errDesignBusy        = errors.New("The runner is busy. No changes were saved. Read the drawing again and retry shortly.")
	errPencilUnavailable = errors.New("The OpenPencil tools are unavailable.")
	errPencilChanged     = store.NewDomainError("The design file changed since you read it.")
)

// openPencilInput addresses the pinned runtime. Its document name is assigned by the server.
type openPencilInput struct {
	Operation string          `json:"operation"`
	Tool      string          `json:"tool,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	CanSave   bool            `json:"canSave"`
}

func pencilInput(req *linkv1.OpenPencilRequest) (openPencilInput, error) {
	in := openPencilInput{Operation: req.GetOperation(), Tool: req.GetTool()}
	switch in.Operation {
	case "list", "describe", "save":
		if (in.Operation != "describe" && in.Tool != "") ||
			(in.Operation == "describe" && !pencilToolName.MatchString(in.Tool)) ||
			req.GetArgumentsJson() != "" || req.GetBaseSha256() != "" {
			return in, errInvalid
		}
	case "call":
		if !pencilToolName.MatchString(in.Tool) {
			return in, errInvalid
		}
		if req.GetArgumentsJson() == "" {
			in.Arguments = json.RawMessage("{}")
		} else {
			in.Arguments = json.RawMessage(req.GetArgumentsJson())
		}
		var object map[string]json.RawMessage
		if len(in.Arguments) > pencilResultLimit || json.Unmarshal(in.Arguments, &object) != nil || object == nil {
			return in, errInvalid
		}
		if base := req.GetBaseSha256(); base != "" && (len(base) != sha256.Size*2 || !validCommit(base)) {
			return in, errInvalid
		}
	default:
		return in, errInvalid
	}
	return in, nil
}

func pencilRefusal(err error) (*linkv1.CallToolResponse, error) {
	kind := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST
	if errors.Is(err, errDesignBusy) {
		kind = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
		Kind: kind, Sentence: err.Error(),
	}}}, nil
}

type pencilDesign struct {
	editorFile
	revision uint64
	mock     bool
}

type pencilOutput struct {
	answer       *linkv1.OpenPencilResult
	base         [sha256.Size]byte
	updated      []byte
	commit       *linkv1.CommitDesign
	removedLayer error
}

func (s *Service) callOpenPencil(ctx context.Context, tx *store.Tx, work designWork, id string, req *linkv1.OpenPencilRequest) (*linkv1.CallToolResponse, error) {
	in, err := pencilInput(req)
	if err != nil {
		return pencilRefusal(err)
	}
	c := work.c
	var design pencilDesign
	var extension, lockFile string
	save := in.Operation == "save"
	if in.Operation == "call" || save {
		design, err = pencilDesignPath(ctx, tx, c)
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errNoDesign) {
			return pencilRefusal(errors.New("There is no design file recorded in this checkout."))
		}
		if err != nil {
			return nil, err
		}
		extension = strings.ToLower(path.Ext(design.name))
		if !validPath(design.name) || (extension != ".fig" && extension != ".pen") {
			return pencilRefusal(errors.New("OpenPencil can read a recorded .fig or .pen file."))
		}
		if save && extension != ".fig" {
			return pencilRefusal(errors.New("OpenPencil can save only a .fig file."))
		}
		if req.GetBaseSha256() != "" || save {
			if design.writer.checkout == "" {
				return pencilRefusal(errors.New("The drawing was kept on the import branch and is read-only."))
			}
			level, err := agents.EffectiveLevel(ctx, tx, c.agent)
			if err != nil {
				return nil, err
			}
			if !agents.CanSaveDrawing(level) {
				return pencilRefusal(errors.New("OpenPencil cannot save at the current permission level. Pause drawing edits until the owner allows edits without a prompt."))
			}
			in.CanSave = true
			// A save only waits for already authorized edits. Let teammates
			// share that export and keep editing while it runs.
			if !save {
				lockFile = design.name
			}
		}
	}
	out, err := outsideDesignWithCleanup(ctx, s, work, "editor", design, func(ctx context.Context) (pencilOutput, error) {
		var output pencilOutput
		// Runner sessions address working files. A kept drawing is only
		// available at the verified commit, just as in the visual editor.
		if extension == ".fig" && design.writer.checkout != "" {
			prepared, err := s.prepareDesign(ctx, c, design.name, in, req.GetBaseSha256())
			if err != nil {
				return output, err
			}
			if prepared != nil {
				return *prepared, nil
			}
		}
		if save {
			return output, errPencilUnavailable
		}
		var document []byte
		answer := new(linkv1.OpenPencilResult)
		if in.Operation == "call" {
			data, err := s.readEditorFile(ctx, design.editorFile)
			if err != nil {
				return output, publicError(err)
			}
			document = data
			output.base = sha256.Sum256(data)
			answer.Sha256 = hex.EncodeToString(output.base[:])
			if in.CanSave && answer.Sha256 != req.GetBaseSha256() {
				return output, errPencilChanged
			}
		}
		result, updated, err := s.runOpenPencil(ctx, in, extension, document)
		if err != nil {
			return output, err
		}
		if updated != nil && (!in.CanSave || extension != ".fig") {
			return output, errInvalid
		}
		answer.ResultJson = string(result)
		output.answer, output.updated = answer, updated
		return output, nil
	}, lockFile, func(out *pencilOutput) {
		if out.commit != nil {
			s.discardDesign(ctx, c.place, out.commit)
		}
	})
	if err != nil {
		var rpc *connect.Error
		if errors.As(err, &rpc) {
			return nil, err
		}
		return pencilRefusal(err)
	}
	if out == nil {
		return &linkv1.CallToolResponse{}, nil
	}
	reply := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Openpencil{Openpencil: out.answer}}
	if save {
		return reply, publishDesignSave(tx, target{repositoryID: c.repositoryID})
	}
	if out.updated == nil && out.commit == nil {
		return reply, nil
	}

	// This pass has rechecked permission, revision and checkout with the
	// upload slot held. The runner checks the digest and deduplicates by ID.
	return link.FinalToolStep(ctx, func(ctx context.Context) link.ToolCompletion {
		ctx, cancel := s.designContext(ctx, work)
		defer cancel()
		var digest []byte
		var status int
		if out.commit != nil {
			digest, status = s.commitDesign(ctx, c.place, id, out)
		} else {
			digest, status = s.uploadDesign(ctx, c.place, id, design.name, out.base[:], out.updated)
		}
		return func(tx *store.Tx) (*linkv1.CallToolResponse, error) {
			switch status {
			case http.StatusNoContent:
				out.answer.Sha256, out.answer.Saved = hex.EncodeToString(digest), out.updated != nil
				return reply, publishDesignSave(tx, target{repositoryID: c.repositoryID})
			case http.StatusPreconditionFailed:
				if out.removedLayer != nil {
					return pencilRefusal(out.removedLayer)
				}
				return pencilRefusal(errPencilChanged)
			case http.StatusTooManyRequests:
				return pencilRefusal(errDesignBusy)
			case http.StatusForbidden:
				return pencilRefusal(errors.New("The design file is read-only."))
			default:
				return pencilRefusal(errors.New("The machine could not confirm the design file save."))
			}
		}
	})
}

func pencilDesignPath(ctx context.Context, q querier, c caller) (pencilDesign, error) {
	if c.kind == "repository" {
		record, err := selectDesign(ctx, q, c.repositoryID)
		file := editorFile{name: record.record.GetFile(), writer: c.place}
		if record.kept {
			file = editorFile{name: record.record.GetFile(), commit: record.record.GetCommit(), read: record.place}
		}
		return pencilDesign{editorFile: file, revision: record.number}, err
	}
	if c.kind == "import" {
		// A repository revision can precede the first sample page. Its durable
		// checkout is for committed reads only. Edit in the registering worktree.
		record, err := selectDesign(ctx, q, c.repositoryID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return pencilDesign{}, err
		}
		if err == nil && record.machine == c.machine {
			var bound bool
			if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_design_checkouts
				WHERE project_id=$1 AND revision=$2 AND checkout_path=$3)`,
				c.projectID, record.number, c.checkout).Scan(&bound); err != nil {
				return pencilDesign{}, err
			}
			if bound {
				return pencilDesign{editorFile: editorFile{name: record.record.GetFile(), writer: c.place}, revision: record.number}, nil
			}
		}
	}
	record, err := selectMock(ctx, q, c.target.key(), "", 0)
	if err != nil {
		return pencilDesign{}, err
	}
	if record.machine != c.machine || record.checkout != c.checkout || record.record.GetDesignFile() == "" {
		return pencilDesign{}, errNoDesign
	}
	return pencilDesign{editorFile: editorFile{name: record.record.GetDesignFile(), writer: c.place}, revision: uint64(record.number), mock: true}, nil
}

func (s *Service) inspectFonts(ctx context.Context, file editorFile) []string {
	ext := strings.ToLower(path.Ext(file.name))
	if s.options.EditorToolsURL == "" || (ext != ".fig" && ext != ".pen") {
		return nil
	}
	data, err := s.readEditorFile(ctx, file)
	if err != nil {
		return nil
	}
	result, updated, err := s.runOpenPencil(ctx, openPencilInput{Operation: "inspect_fonts"}, ext, data)
	var names []string
	if err != nil || updated != nil || json.Unmarshal(result, &names) != nil {
		return nil
	}
	names = slices.DeleteFunc(names, func(name string) bool {
		return strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) != -1
	})
	slices.Sort(names)
	return slices.Compact(names)
}

// Keep just the last successful font report, never the document. The
// single non-drawing slot serializes lookup and fill across viewers.
type fontReport struct {
	digest    [sha256.Size]byte
	extension string
	result    json.RawMessage
}

func (s *Service) runOpenPencil(ctx context.Context, input openPencilInput, extension string, document []byte) (json.RawMessage, []byte, error) {
	u, err := url.Parse(s.options.EditorToolsURL)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, nil, errPencilUnavailable
	}
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "/tool", "", "", ""
	// Allow the two-minute child deadline plus the document transfer.
	timeout := 150 * time.Second
	if input.Operation == "ui_import" {
		// Leave time for the five-minute editor job and both file transfers.
		timeout = 330 * time.Second
	}
	// Queueing and the request share the same deadline.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var report fontReport
	if input.Operation != "ui_import" {
		select {
		case s.editorOther <- struct{}{}:
			defer func() { <-s.editorOther }()
		case <-ctx.Done():
			return nil, nil, errEditorWait
		}
		if input.Operation == "inspect_fonts" {
			report.digest, report.extension = sha256.Sum256(document), extension
			if cached := s.lastFonts; cached.result != nil && cached.digest == report.digest && cached.extension == extension {
				return cached.result, nil, nil
			}
		}
	}
	select {
	case s.editorSlots <- struct{}{}:
		defer func() { <-s.editorSlots }()
	case <-ctx.Done():
		return nil, nil, errEditorWait
	}
	if ctx.Err() != nil {
		return nil, nil, errEditorWait
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	var metadata bytes.Buffer
	encoder := json.NewEncoder(&metadata)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(input); err != nil {
		return nil, nil, errInvalid
	}
	_ = form.WriteField("request", string(bytes.TrimSpace(metadata.Bytes())))
	if extension != "" {
		part, _ := form.CreateFormFile("document", "document"+extension)
		_, _ = part.Write(document)
	}
	_ = form.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), &body)
	if err != nil {
		return nil, nil, errPencilUnavailable
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	client := &http.Client{Transport: s.options.EditorTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return nil, nil, errPencilUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnprocessableEntity {
		var refused struct{ Error string }
		if json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&refused) == nil &&
			refused.Error != "" && len(refused.Error) <= 1024 && !strings.ContainsRune(refused.Error, 0) {
			return nil, nil, errors.New(refused.Error)
		}
	}
	if response.StatusCode != http.StatusOK {
		return nil, nil, errPencilUnavailable
	}
	limit := int64(pencilResultLimit)
	if input.Operation == "ui_import" {
		limit = uiBytes
	}
	result, updated, err := readOpenPencilResponse(response, limit)
	if input.Operation == "inspect_fonts" && err == nil && updated == nil {
		var names []string
		if json.Unmarshal(result, &names) == nil && names != nil {
			report.result = result
			s.lastFonts = report
		}
	}
	return result, updated, err
}

func readOpenPencilResponse(response *http.Response, limit int64) (json.RawMessage, []byte, error) {
	kind, params, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/form-data" || params["boundary"] == "" {
		return nil, nil, errPencilUnavailable
	}
	body := io.LimitReader(response.Body, maxDesignSave+limit+(64<<10))
	form := multipart.NewReader(body, params["boundary"])
	result, err := readPencilPart(form, "result", limit)
	if err != nil || !json.Valid(result) {
		return nil, nil, errPencilUnavailable
	}
	document, err := readPencilPart(form, "document", maxDesignSave)
	switch {
	case errors.Is(err, io.EOF):
		return result, nil, nil
	case err != nil || len(document) == 0:
		return nil, nil, errPencilUnavailable
	}
	if _, err := form.NextPart(); err != io.EOF {
		return nil, nil, errPencilUnavailable
	}
	return result, document, nil
}

func readPencilPart(form *multipart.Reader, name string, limit int64) ([]byte, error) {
	part, err := form.NextPart()
	if err != nil {
		return nil, err
	}
	if part.FormName() != name {
		return nil, errPencilUnavailable
	}
	content, err := io.ReadAll(io.LimitReader(part, limit+1))
	if err != nil || int64(len(content)) > limit {
		return nil, errPencilUnavailable
	}
	return content, nil
}
