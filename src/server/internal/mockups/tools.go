package mockups

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var screenID = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

func validPath(name string) bool {
	if name == "" || len(name) > 4096 || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\\") {
		return false
	}
	for element := range strings.SplitSeq(name, "/") {
		if element == "" || element == "." || element == ".." || strings.EqualFold(element, ".git") {
			return false
		}
	}
	return true
}

func validCommit(commit string) bool {
	if (len(commit) != 40 && len(commit) != 64) || strings.ToLower(commit) != commit {
		return false
	}
	_, err := hex.DecodeString(commit)
	return err == nil
}

// mockPaths checks a whole record and returns the paths that it names.
func mockPaths(req *linkv1.RecordMocksRequest) ([]string, error) {
	if req == nil || !validCommit(req.GetCommit()) || len(req.Note) > 4096 {
		return nil, errInvalid
	}
	if site := req.PreviewSite; site != nil && !importlimits.ValidPreviewSite(site.Command, site.Port) {
		return nil, errInvalid
	}
	var paths []string
	screens := make(map[string]bool)
	for _, screen := range req.Screens {
		id := screen.GetId()
		kind := screen.GetKind()
		if !screenID.MatchString(id) || screens[id] || screen.GetName() == "" ||
			(kind != linkv1.ScreenKind_SCREEN_KIND_PHONE && kind != linkv1.ScreenKind_SCREEN_KIND_DESKTOP) ||
			!validPath(screen.GetPath()) || len(screen.States) > 16 {
			return nil, errInvalid
		}
		screens[id] = true
		paths = append(paths, screen.Path)
		names := make(map[string]bool)
		for _, state := range screen.States {
			name := state.GetName()
			if name == "" || names[name] || !validPath(state.GetPath()) {
				return nil, errInvalid
			}
			names[name] = true
			paths = append(paths, state.Path)
		}
	}
	components := make(map[string]bool)
	for _, component := range req.Components {
		id := component.GetId()
		if !validID(id) || components[id] || component.GetName() == "" {
			return nil, errInvalid
		}
		components[id] = true
		for _, screen := range component.ScreenIds {
			if !screens[screen] {
				return nil, errInvalid
			}
		}
		for _, name := range []string{component.DemoPath, component.SourcePath} {
			if name != "" {
				if !validPath(name) {
					return nil, errInvalid
				}
				paths = append(paths, name)
			}
		}
	}
	for _, field := range req.Fields {
		if field.GetEntity() == "" || field.GetName() == "" || field.GetMatch() < linkv1.FieldMatch_FIELD_MATCH_MATCHES ||
			field.GetMatch() > linkv1.FieldMatch_FIELD_MATCH_UNCHECKED {
			return nil, errInvalid
		}
		for _, id := range field.ScreenIds {
			if !screens[id] {
				return nil, errInvalid
			}
		}
	}
	if name := req.GetDesignFile(); name != "" {
		if !validPath(name) {
			return nil, errInvalid
		}
		paths = append(paths, name)
	}
	return paths, checkRecordSize(req, paths)
}

// validReply checks a reply's own values. The comment and the revision are checked in the write.
func validReply(req *linkv1.ReplyOnMockupRequest) (int64, error) {
	id, err := strconv.ParseInt(req.GetCommentId(), 10, 64)
	text := req.GetText()
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != req.GetCommentId() ||
		len(text) > 4096 || strings.TrimSpace(text) == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) ||
		(req.Rev != nil && req.GetRev() == 0) {
		return 0, errInvalid
	}
	return id, nil
}

func nextScreen(old *screenState, changed bool) (uint32, webv1.MockStatus) {
	switch {
	case old == nil:
		return 1, webv1.MockStatus_MOCK_STATUS_DRAFT
	case changed:
		return old.rev + 1, webv1.MockStatus_MOCK_STATUS_CHANGED
	default:
		return old.rev, old.status
	}
}

func screenFingerprint(screen *linkv1.MockScreenRecord, objects map[string]string) []byte {
	hash := sha256.New()
	hash.Write([]byte(objects[screen.Path]))
	for _, state := range screen.States {
		hash.Write([]byte{0})
		hash.Write([]byte(state.Name))
		hash.Write([]byte{0})
		hash.Write([]byte(objects[state.Path]))
	}
	return hash.Sum(nil)
}

type previewProblem struct {
	detail  string
	outside bool
}

func (p *previewProblem) Error() string { return p.detail }

func previewFailure(failure *linkv1.CallError) *previewProblem {
	name := failure.GetPreviewPath()
	if name == "" || len(name) > 240 || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\\\n\r\t") {
		return nil
	}
	if failure.Kind == linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE {
		// This is a quoted reference for the agent, never a path to open.
		if clean := path.Clean(name); clean == ".." || strings.HasPrefix(clean, "../") {
			return &previewProblem{outside: true, detail: fmt.Sprintf("The preview reference %q leaves the repository. Point it to a file in the preview folder.", name)}
		}
		if validPath(name) {
			return &previewProblem{outside: true, detail: fmt.Sprintf("The file %q is outside the folders served by the preview. Move it into the preview folder or correct the reference.", name)}
		}
		return nil
	}
	if !validPath(name) {
		return nil
	}
	if failure.Kind == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		return &previewProblem{detail: fmt.Sprintf("Commit the missing local preview file %q or correct its reference.", name)}
	}
	return &previewProblem{detail: fmt.Sprintf("Check the local references in %q. Studio could not read them.", name)}
}

func (s *Service) resolveObjects(ctx context.Context, checkout place, commit string, paths []string) (map[string]string, error) {
	return s.resolveInputObjects(ctx, checkout, commit, paths, true)
}

// Preview registration follows static references. Matching a browser read
// instead requires the raw object of every file served for that observation.
func (s *Service) resolveInputObjects(ctx context.Context, checkout place, commit string, paths []string, dependencies bool) (map[string]string, error) {
	objects := make(map[string]string, len(paths))
	unique := make([]string, 0, len(paths))
	for _, name := range paths {
		if _, exists := objects[name]; !exists {
			unique = append(unique, name)
			objects[name] = ""
		}
	}
	// Long paths can fill a link message before the 600-path limit is reached.
	for {
		count, size := 0, 0
		for count < min(600, len(unique)) && size+len(unique[count])+4 <= 48<<10 {
			size += len(unique[count]) + 4
			count++
		}
		batch := unique[:count]
		resolved, err := s.call(ctx, checkout, machinecalls.Request{Call: &linkv1.MachineCall{
			Kind: &linkv1.MachineCall_ResolveObjects{ResolveObjects: &linkv1.ResolveObjects{Commit: commit, Paths: batch, PreviewDependencies: dependencies}},
		}})
		if err != nil {
			return nil, err
		}
		if failure := resolved.Reply.GetError(); failure != nil {
			if problem := previewFailure(failure); problem != nil {
				return nil, problem
			}
			if failure.Kind == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
				return nil, errMissingPath
			}
		}
		values := resolved.Reply.GetResolveObjects().GetObjects()
		if resolved.Reply.GetResolveObjects() == nil || len(values) != len(batch) {
			return nil, errMachineReply
		}
		for i, value := range values {
			if value == "" {
				// A removed file invalidates just the earlier observations
				// that read it. Registration itself still requires every path.
				if !dependencies {
					continue
				}
				return nil, errMissingPath
			}
			if !validCommit(value) {
				return nil, errMachineReply
			}
			objects[batch[i]] = value
		}
		unique = unique[count:]
		if len(unique) == 0 {
			return objects, nil
		}
	}
}

var (
	errDesignCheckout = errors.New("The repository's design records are written from its main checkout.")
	errDesignProject  = errors.New("Record the design from the active import project on its checkout machine.")
	errPreviewOptions = errors.New("Invalid preview options. Use a desktop or phone viewport, at most three click selectors, four root data attributes and sixteen distinct CSS property names. Use a style selector only with properties. Omit the cursor.")
	errLiveSelection  = errors.New("For a live preview provide a preview ID and a relative route starting with /. Omit screen, component and state.")
	errSavedSelection = errors.New("For a saved preview choose exactly one screen or component. Omit the route and preview ID. Only screens accept state.")
	errPreviewOnly    = errors.New("The preview ID, route, screenshot and style options require kind preview.")
)

func toolRefusal(err error) (*linkv1.CallToolResponse, error) {
	kind := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST
	switch err {
	case errMissingPath:
		kind = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOCK_PATH_MISSING
	case errUnknownComment:
		kind = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_MOCK_COMMENT
	case errPencilChanged, errDrawingCopy, errDesignUnread, errInvalid, errPartSize, errRecordSize, errNoCheckout, errMachineReply, errDesignCheckout, errDesignProject, errPreviewOptions, errLiveSelection, errSavedSelection, errPreviewOnly:
	default:
		if problem, ok := err.(*previewProblem); ok {
			if !problem.outside {
				kind = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOCK_PATH_MISSING
			}
		} else if !errors.Is(err, errDrawingMissing) {
			return nil, publicError(err)
		}
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{
		Refusal: &linkv1.ToolRefusal{Kind: kind, Sentence: err.Error()},
	}}, nil
}

func checkImportWork(ctx context.Context, tx *store.Tx, caller caller, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	if refusal, err := checkImportPreview(ctx, tx, caller, req); err != nil || refusal != nil {
		return refusal, err
	}
	if caller.kind == "import" && (req.GetRecordDesign() != nil || req.GetRecordMocks() != nil || req.GetOpenpencil().GetBaseSha256() != "" || req.GetOpenpencil().GetOperation() == "save" || req.GetRecordUiInventory() != nil || req.GetDecideUiRegion() != nil || req.GetCaptureUiPage() != nil || req.GetAddUiFlow() != nil) {
		allowed, err := projects.ImportWorkApproved(ctx, tx, caller.projectID, false)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return previewUnavailable(uiUnapproved), nil
		}
	}
	return nil, nil
}

// CallTool records artifacts of the caller's checkout in the link's write.
func (s *Service) CallTool(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	role, err := agents.CheckToolAgent(ctx, tx, machineID, req.GetAgentId())
	if err != nil {
		return nil, err
	}
	caller, err := toolCaller(ctx, tx, machineID, req.GetAgentId())
	if err != nil {
		return toolRefusal(err)
	}
	if caller.kind == "repository" && role == "repository_chat" {
		// Repository chats share the repository agent's design tools.
		role = "lead"
	}
	if caller.kind == "repository" && role != "lead" {
		return toolRefusal(errInvalid)
	}
	if agentactions.UIListTool(req.GetOpenpencil()) != "" {
		return s.uiListTool(ctx, tx, caller, role, req)
	}
	refusal, err := checkImportWork(ctx, tx, caller, req)
	if err != nil {
		return nil, err
	}
	if req.GetAddUiFlow() != nil {
		return s.prepareFlows(ctx, tx, caller, role, req, refusal, singleUIJob)
	}
	if refusal != nil {
		return refusal, nil
	}
	work := designWork{c: caller, role: role, start: req.StartId}
	if req.GetOpenpencil() != nil || req.GetRecordDesign() != nil || req.GetReadDesignRecord().GetKind() == "verify_design" || req.GetRecordMocks() != nil || req.GetRecordUiInventory() != nil {
		if stopping, err := agents.Stopping(ctx, tx, caller.machine, caller.agent, req.StartId); err != nil {
			return nil, err
		} else if stopping {
			return pencilRefusal(errUIStopping)
		}
	}
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_DecideUiRegion:
		if role == "builder" {
			return toolRefusal(errInvalid)
		}
		extras, err := uiScope(ctx, tx, caller, role)
		if err != nil {
			return nil, err
		}
		return decideUI(ctx, tx, caller.repositoryID, caller.projectID, extras, tool.DecideUiRegion)
	case *linkv1.CallToolRequest_CheckUiItem, *linkv1.CallToolRequest_CaptureUiPage:
		team, err := uiTeam(ctx, tx, caller, role)
		if err != nil {
			return nil, err
		}
		return s.prepareUI(ctx, tx, caller, role, req, func(ctx context.Context, work uiWork) (*linkv1.CallToolResponse, error) {
			return singleUIJob(ctx, func(ctx context.Context) (*linkv1.CallToolResponse, error) {
				call := &drawingCall{project: caller.projectID, agent: caller.agent, team: team, tool: "check_ui_item", key: req.GetCheckUiItem().GetKey(), running: true}
				if capture := req.GetCaptureUiPage(); capture != nil {
					call.tool, call.key = "capture_ui_page", capture.GetKey()
				}
				s.beginDrawing(call)
				reply, err := work(context.WithValue(ctx, drawingContext{}, call))
				s.endDrawing(call, err == nil && reply != nil && reply.GetRefusal() == nil)
				return reply, err
			})
		})
	case *linkv1.CallToolRequest_RecordUiInventory:
		return s.recordUIInventory(ctx, tx, work, tool.RecordUiInventory)
	case *linkv1.CallToolRequest_ReadDesignRecord:
		if r := tool.ReadDesignRecord; r.GetKind() == "preview_review" {
			if role != "reviewer" || caller.kind != "import" || !proto.Equal(r, &linkv1.ReadDesignRecordRequest{Kind: "preview_review", Cursor: r.Cursor}) {
				return toolRefusal(errInvalid)
			}
			return s.reviewSweep(ctx, tx, caller, r.GetCursor())
		}
		if tool.ReadDesignRecord.GetKind() == "preview" {
			if !validBrowserOptions(tool.ReadDesignRecord) {
				for i, property := range tool.ReadDesignRecord.StyleProperties {
					if !cssProperty.MatchString(property) {
						return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: fmt.Sprintf("Style property %d is invalid. Use up to 100 letters, digits, underscores or hyphens. The first character cannot be a digit.", i+1)}}}, nil
					}
				}
				return toolRefusal(errPreviewOptions)
			}
			if tool.ReadDesignRecord.PreviewId != nil {
				if _, err := liveRoute(tool.ReadDesignRecord); err != nil {
					return toolRefusal(errLiveSelection)
				}
			} else if _, err := previewSelection(tool.ReadDesignRecord); err != nil {
				return toolRefusal(errSavedSelection)
			}
			caller.reviewing = role == "reviewer"
			return s.reviewPreview(ctx, tx, caller, tool.ReadDesignRecord)
		}
		if tool.ReadDesignRecord.PreviewId != nil || tool.ReadDesignRecord.Route != nil || tool.ReadDesignRecord.Screenshot || hasStyleOptions(tool.ReadDesignRecord) {
			return toolRefusal(errPreviewOnly)
		}
		return s.readDesignRecord(ctx, tx, work, tool.ReadDesignRecord)
	case *linkv1.CallToolRequest_Openpencil:
		if caller.kind == "repository" && !caller.mainCheckout {
			return toolRefusal(errDesignCheckout)
		}
		return s.callOpenPencil(ctx, tx, work, req.GetCallId(), tool.Openpencil)
	case *linkv1.CallToolRequest_RecordMocks:
		if caller.kind == "repository" && !caller.mainCheckout {
			return toolRefusal(errDesignCheckout)
		}
		return s.recordMocks(ctx, tx, work, tool.RecordMocks)
	case *linkv1.CallToolRequest_RecordDesign:
		origin := caller
		if caller.kind != "repository" {
			if role == "team_lead" {
				extras, err := projects.ImportExtras(ctx, tx, caller.projectID)
				if err != nil {
					return nil, err
				}
				for _, cell := range extras.GetCells() {
					if cell.Timing != webv1.ImportExtraChoice_TIMING_NOW || cell.Part != webv1.ImportPart_IMPORT_PART_INTERFACE {
						continue
					}
					path, _, err := sharedUIPath(ctx, tx, caller)
					if err != nil {
						return nil, err
					}
					if path == tool.RecordDesign.GetFile() {
						return previewUnavailable("Only the Import lead can register the shared interface drawing."), nil
					}
					break
				}
			}
			// The watch outlives the import worktree. A direct import can
			// precede the repository chat, so use the project's linked folder.
			var checkout string
			err := tx.QueryRow(ctx, `SELECT coalesce(f.resolved_path, '')
				FROM projects p LEFT JOIN repository_folders f
				ON f.id=p.folder_id AND f.repository_id=p.repository_id
				AND f.machine_id=p.machine_id AND f.machine_id=$3
				WHERE p.id=$1 AND p.repository_id=$2 AND p.kind='import'
				AND NOT p.deleted AND NOT p.archived`,
				caller.projectID, caller.repositoryID, caller.machine).Scan(&checkout)
			if errors.Is(err, pgx.ErrNoRows) {
				return toolRefusal(errDesignProject)
			}
			if err != nil {
				return nil, err
			}
			if checkout == "" {
				return toolRefusal(errNoCheckout)
			}
			caller.projectID = ""
			caller.checkout = checkout
		}
		// The revision lives at the repository checkout. Only the import
		// lead's own worktree holds the current shared drawing.
		var drawing *place
		if origin.kind == "import" && role == "lead" {
			drawing = &origin.place
		}
		result, err := s.recordDesign(ctx, tx, work, caller, tool.RecordDesign, drawing)
		if err != nil {
			return toolRefusal(err)
		}
		if result == nil {
			return &linkv1.CallToolResponse{}, nil
		}
		if origin.kind == "import" {
			_, err := tx.Exec(ctx, `INSERT INTO import_design_checkouts(project_id, revision, checkout_path)
				VALUES ($1, $2, $3) ON CONFLICT (project_id) DO UPDATE
				SET revision=excluded.revision, checkout_path=excluded.checkout_path`,
				origin.projectID, result.Revision, origin.checkout)
			if err != nil {
				return nil, err
			}
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RecordDesign{RecordDesign: result}}, nil
	case *linkv1.CallToolRequest_ReplyOnMockup:
		id, err := validReply(tool.ReplyOnMockup)
		if err != nil {
			return toolRefusal(err)
		}
		result, err := saveReply(ctx, tx, caller, id, tool.ReplyOnMockup)
		if errors.Is(err, errInvalid) || errors.Is(err, errUnknownComment) {
			return toolRefusal(err)
		}
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReplyOnMockup{ReplyOnMockup: result}}, nil
	default:
		return nil, connect.NewError(connect.CodeUnimplemented, errInvalid)
	}
}

// ImportAssets attaches reviewed references to the current clone. A portable
// file cannot supply a machine, an absolute checkout or an approval.
func (s *Service) ImportAssets(ctx context.Context, tx *store.Tx, repo, machine, checkout, head, design string, paths []string, data []byte) error {
	index, err := readPortable(data, head, design, paths)
	if err != nil {
		return publicError(err)
	}
	c := caller{target: target{repositoryID: repo}, place: place{machine: machine, checkout: checkout}, kind: "repository", mainCheckout: true}
	if design != "" {
		d := index.Design
		if d == nil {
			d = &linkv1.RecordDesignRequest{File: design, Commit: head}
		}
		if err := s.validateDesign(ctx, c.place, d); err != nil {
			return publicError(err)
		}
		if _, err := resolveTarget(ctx, tx, c.target, true); err != nil {
			return publicError(err)
		}
		// The import measures its verified interface against the content of the newest revision.
		info, kind := s.statDesignFile(ctx, c.place, d.File, &d.Commit)
		if info == nil && kind == linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER {
			return publicError(errDesignUnread)
		}
		var digest []byte
		if info.GetSize() > 0 && len(info.GetSha256()) == sha256.Size {
			digest = info.Sha256
		}
		if _, err := saveDesign(ctx, tx, c, d, digest, index.Outdated); err != nil {
			return publicError(err)
		}
	}
	req := index.Mockups
	if len(paths) == 0 && len(req.GetComponents()) == 0 {
		// An empty revision retires the last preview when all pages went stale.
		last, err := selectMock(ctx, tx, c.target.key(), "", 0)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if last.agent != "" || len(last.record.Screens)+len(last.record.Components) == 0 {
			return nil
		}
	}
	if req == nil {
		req = &linkv1.RecordMocksRequest{Commit: head}
		for _, name := range paths {
			sum := sha256.Sum256([]byte(name))
			req.Screens = append(req.Screens, &linkv1.MockScreenRecord{Id: "screen-" + hex.EncodeToString(sum[:8]), Name: name, Path: name, Kind: linkv1.ScreenKind_SCREEN_KIND_DESKTOP})
		}
	}
	checked, err := mockPaths(req)
	if err != nil {
		return publicError(err)
	}
	var objects map[string]string
	if len(checked) > 0 {
		objects, err = s.resolveObjects(ctx, c.place, head, checked)
	}
	if err != nil {
		return publicError(err)
	}
	saved, err := saveMocks(ctx, tx, c, req, objects)
	if err != nil {
		return err
	}
	// A setup is committed only after its reviews and the owner's delivery, so its screens are done.
	return approveMocks(ctx, tx, c.target, saved.Revision)
}

// AdoptAssets names the revisions that ImportAssets recorded at a commit, and approves its mockups when
// nothing newer replaced them. A revision is zero when the setup of the commit recorded none.
func (s *Service) AdoptAssets(ctx context.Context, tx *store.Tx, repo, commit string) (design, mockups int64, err error) {
	t := target{repositoryID: repo}
	if _, err = resolveTarget(ctx, tx, t, true); err != nil {
		return 0, 0, publicError(err)
	}
	// Only an applied setup records a revision without an agent.
	design, err = appliedRevision(ctx, tx, `SELECT revision,record FROM design_file_revisions
 WHERE repository_id=$1 AND agent_id='' ORDER BY revision DESC`, repo, commit, new(linkv1.RecordDesignRequest))
	if err != nil {
		return 0, 0, err
	}
	mockups, err = appliedRevision(ctx, tx, `SELECT revision,record FROM mockup_revisions
 WHERE scope=$1 AND agent_id='' ORDER BY revision DESC`, t.key(), commit, new(linkv1.RecordMocksRequest))
	if err != nil || mockups == 0 {
		return design, 0, err
	}
	var newest int64
	if err = tx.QueryRow(ctx, "SELECT max(revision) FROM mockup_revisions WHERE scope=$1", t.key()).Scan(&newest); err != nil || newest != mockups {
		return design, mockups, err
	}
	if err = approveMocks(ctx, tx, t, uint32(mockups)); err != nil {
		return 0, 0, err
	}
	return design, mockups, publishMocks(tx, t)
}

func appliedRevision(ctx context.Context, tx *store.Tx, query, key, commit string, record interface {
	proto.Message
	GetCommit() string
}) (int64, error) {
	rows, err := tx.Query(ctx, query, key)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var revision int64
		var data []byte
		if err := rows.Scan(&revision, &data); err != nil {
			return 0, err
		}
		if err := proto.Unmarshal(data, record); err != nil {
			return 0, err
		}
		if record.GetCommit() == commit {
			return revision, nil
		}
	}
	return 0, rows.Err()
}
