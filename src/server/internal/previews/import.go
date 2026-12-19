package previews

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// StartImportPreview takes the checkout and machine only from the working
// lead's project. It cannot edit an existing owner-defined preview.
func (s *Service) StartImportPreview(ctx context.Context, tx *store.Tx, machine string, req *link.CallToolRequest) (*link.CallToolResponse, error) {
	refuse := func(message string) (*link.CallToolResponse, error) {
		return &link.CallToolResponse{Result: &link.CallToolResponse_Refusal{Refusal: &link.ToolRefusal{Kind: link.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: message}}}, nil
	}
	const denied = "Only the active import lead or its team lead can start a managed preview after the owner chooses Prepare when needed. Otherwise leave preparation to the owner."
	if !s.options.ImportSetup {
		return refuse(denied)
	}
	msg := req.GetStartImportPreview()
	if !validText(msg.GetName(), maxNameBytes) {
		return refuse(errName.Error())
	}
	if !validText(msg.Command, maxCommandBytes) {
		return refuse(errCommand.Error())
	}
	if msg.Port < 1 || msg.Port > 65535 {
		return refuse(errPort.Error())
	}
	var project, path string
	err := tx.QueryRow(ctx, `SELECT p.id,a.worktree_path FROM projects p
        JOIN import_options o ON p.id=o.project_id
        JOIN project_stages ps ON p.id=ps.project_id
        JOIN agents a ON a.project_id=p.id
        WHERE a.id=$1 AND ((a.role='lead' AND p.lead_agent_id=a.id)
          OR (a.role='team_lead' AND a.started_by_agent_id=p.lead_agent_id AND ps.phase_id='import'
              AND EXISTS (SELECT 1 FROM teams t JOIN sprints sp ON sp.id=ANY(t.sprint_ids)
                  WHERE t.id=a.id AND t.project_id=p.id AND NOT t.deleted AND sp.project_id=p.id AND sp.phase_id <> 'done')))
          AND a.state='working' AND a.machine_id=$2
          AND a.permission_level<>$3 AND p.machine_id=$2 AND a.worktree_path<>''
          AND p.import_start_commit IS NOT NULL AND p.import_request_id IS NOT NULL
          AND o.setup_policy='prepare' AND NOT o.promoted AND NOT p.archived AND NOT p.deleted
          AND ps.phase_id IN ('define','import') FOR UPDATE`,
		req.AgentId, machine, int32(web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)).Scan(&project, &path)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(denied)
	}
	if err != nil {
		return nil, err
	}
	target, err := foldertarget.ForPath(ctx, tx, machine, path)
	if err != nil {
		return nil, err
	}
	if target.GetKind() != link.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		return refuse(denied)
	}
	if err := s.requireConnected(ctx, tx, machine); err != nil {
		if errors.Is(err, errNotConnected) {
			return refuse(err.Error())
		}
		return nil, err
	}

	r, err := scanRecord(tx.QueryRow(ctx, "SELECT "+recordColumns+" FROM previews v WHERE v.project_id=$1 AND v.name=$2 FOR UPDATE", project, msg.Name))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		id, e := store.NewID()
		if e != nil {
			return nil, e
		}
		r = record{id: id, place: place{projectID: project}, name: msg.Name, command: msg.Command, port: int(msg.Port), machineID: machine}
		if err := insertRecord(ctx, tx, r); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case r.command != msg.Command || r.port != int(msg.Port) || r.machineID != machine:
		return refuse(errNameTaken.Error())
	default:
		var own bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM import_preview_launches WHERE preview_id=$1 AND agent_id=$2 AND checkout=$3)", r.id, req.AgentId, path).Scan(&own); err != nil {
			return nil, err
		}
		if !own {
			return refuse(errNameTaken.Error())
		}
	}
	if !active(r.state) {
		if err := s.enqueuePreview(ctx, tx, r, path, target, true); err != nil {
			return nil, err
		}
		launch, err := store.NewID()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id) VALUES ($1,$2,$3,$4)
          ON CONFLICT(preview_id) DO UPDATE SET launch_id=excluded.launch_id`, r.id, req.AgentId, path, launch); err != nil {
			return nil, err
		}
		r.state = stateStarting
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_StartImportPreview{StartImportPreview: &link.StartImportPreviewResult{PreviewId: r.id, State: r.state}}}, nil
}
