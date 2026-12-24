package mockups

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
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

func mockPaths(req *linkv1.RecordMocksRequest) ([]string, error) {
	if req == nil || !validCommit(req.GetCommit()) || proto.Size(req) > 60<<10 ||
		len(req.Screens) > 64 || len(req.Components) > 128 || len(req.Fields) > 256 || len(req.Note) > 4096 {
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
	return paths, nil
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

func (s *Service) resolveObjects(ctx context.Context, checkout place, commit string, paths []string) (map[string]string, error) {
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
			Kind: &linkv1.MachineCall_ResolveObjects{ResolveObjects: &linkv1.ResolveObjects{Commit: commit, Paths: batch}},
		}})
		if err != nil {
			return nil, err
		}
		if resolved.Reply.GetError().GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			return nil, errMissingPath
		}
		values := resolved.Reply.GetResolveObjects().GetObjects()
		if resolved.Reply.GetResolveObjects() == nil || len(values) != len(batch) {
			return nil, errMachineReply
		}
		for i, value := range values {
			if value == "" {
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
	errDesignRole     = errors.New("Only a lead in the appropriate checkout can write design records or use the editor. Send the evidence to your lead.")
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
	case errInvalid, errNoCheckout, errMachineReply, errDesignRole, errDesignProject, errPreviewOptions, errLiveSelection, errSavedSelection, errPreviewOnly:
	default:
		return nil, publicError(err)
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{
		Refusal: &linkv1.ToolRefusal{Kind: kind, Sentence: err.Error()},
	}}, nil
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
	if refusal, err := checkImportPreview(ctx, tx, caller, role, req); err != nil || refusal != nil {
		return refusal, err
	}
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_DecideUiRegion:
		extras, err := uiScope(ctx, tx, caller, role)
		if err != nil {
			return nil, err
		}
		return decideUI(ctx, tx, caller.repositoryID, caller.projectID, extras, tool.DecideUiRegion)
	case *linkv1.CallToolRequest_CheckUiItem, *linkv1.CallToolRequest_CaptureUiPage, *linkv1.CallToolRequest_AddUiFlow:
		return s.prepareUI(ctx, tx, caller, role, req)
	case *linkv1.CallToolRequest_RecordUiInventory:
		return s.recordUIInventory(ctx, tx, caller, role, tool.RecordUiInventory)
	case *linkv1.CallToolRequest_ReadDesignRecord:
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
		return s.readDesignRecord(ctx, tx, caller.target, tool.ReadDesignRecord)
	case *linkv1.CallToolRequest_Openpencil:
		if (role != "lead" && role != "team_lead") || (caller.kind == "repository" && !caller.mainCheckout) {
			return toolRefusal(errDesignRole)
		}
		return s.callOpenPencil(ctx, tx, caller, req.GetCallId(), tool.Openpencil)
	case *linkv1.CallToolRequest_RecordMocks:
		if (role != "lead" && role != "team_lead") || (caller.kind == "repository" && !caller.mainCheckout) {
			return toolRefusal(errDesignRole)
		}
		paths, err := mockPaths(tool.RecordMocks)
		if err != nil {
			return toolRefusal(err)
		}
		if problem, err := importLinks(ctx, tx, caller.projectID, tool.RecordMocks); err != nil {
			return nil, err
		} else if problem != "" {
			return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{
				Refusal: &linkv1.ToolRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: problem},
			}}, nil
		}
		preview, err := previewCheckout(ctx, tx, caller.projectID, caller.place)
		if err != nil {
			return nil, err
		}
		objects, err := s.resolveObjects(ctx, preview, tool.RecordMocks.Commit, paths)
		if err != nil {
			return toolRefusal(err)
		}
		result, err := saveMocks(ctx, tx, caller, tool.RecordMocks, objects)
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RecordMocks{RecordMocks: result}}, nil
	case *linkv1.CallToolRequest_RecordDesign:
		origin := caller
		if caller.kind != "repository" {
			// Always resolve authority from the stored project and agent. The
			// tool advertisement on a runner is not an authorization check.
			if role != "lead" && role != "team_lead" {
				return toolRefusal(errDesignRole)
			}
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
				caller.projectID, caller.repositoryID, machineID).Scan(&checkout)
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
		result, err := s.recordDesign(ctx, tx, caller, tool.RecordDesign)
		if err != nil {
			return toolRefusal(err)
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
		// The designer of a screen is the lead or team lead that recorded it, so the reply takes
		// the roles that record_mocks takes.
		if role != "lead" && role != "team_lead" {
			return toolRefusal(errDesignRole)
		}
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
		if _, err := s.recordDesign(ctx, tx, c, d); err != nil {
			return publicError(err)
		}
	}
	req := index.Mockups
	if len(paths) == 0 && len(req.GetComponents()) == 0 {
		return nil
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
	objects, err := s.resolveObjects(ctx, c.place, head, checked)
	if err != nil {
		return publicError(err)
	}
	_, err = saveMocks(ctx, tx, c, req, objects)
	return err
}
