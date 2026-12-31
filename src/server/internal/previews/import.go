package previews

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// StartImportPreview derives the checkout and machine from the working
// agent. It cannot edit an existing owner-defined preview.
func (s *Service) StartImportPreview(ctx context.Context, tx *store.Tx, machine string, req *link.CallToolRequest) (*link.CallToolResponse, error) {
	refuse := func(message string) (*link.CallToolResponse, error) {
		return &link.CallToolResponse{Result: &link.CallToolResponse_Refusal{Refusal: &link.ToolRefusal{Kind: link.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: message}}}, nil
	}
	const denied = "No active import checkout matches this agent on this machine."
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
	var project, path, role, reason string
	err := tx.QueryRow(ctx, `SELECT p.id,coalesce(a.worktree_path,''),a.role, CASE
 WHEN NOT (p.import_start_commit IS NOT NULL AND p.import_request_id IS NOT NULL) THEN 'Managed previews require an import started from repository setup.'
 WHEN (NOT p.archived AND NOT p.deleted AND p.import_status=1 AND NOT p.import_end_requested AND ps.phase_id IN ('define','import')) IS NOT TRUE THEN 'Preview launch requires an active import in Define or Import.'
 WHEN (a.state='working' AND p.machine_id=$2) IS NOT TRUE THEN 'Start a preview from a working session on the import machine.'
 WHEN (a.permission_level<>$3) IS NOT TRUE THEN 'A read-only agent cannot launch a preview. Ask the lead for its preview ID.'
 WHEN ((a.role='builder' AND ps.phase_id='import') OR (a.role='lead' AND p.lead_agent_id=a.id)
          OR (a.role='team_lead' AND a.started_by_agent_id=p.lead_agent_id AND ps.phase_id='import'
              AND EXISTS (SELECT 1 FROM teams t JOIN sprints sp ON sp.id=ANY(t.sprint_ids)
                  WHERE t.id=a.id AND t.project_id=p.id AND NOT t.deleted AND sp.project_id=p.id AND sp.phase_id <> 'done'))) IS NOT TRUE THEN 'Only the active import lead, an assigned team lead or a builder on a claimed build task can launch this preview.'
 ELSE '' END
 FROM projects p JOIN import_options o ON p.id=o.project_id JOIN project_stages ps ON p.id=ps.project_id
 JOIN agents a ON a.project_id=p.id WHERE a.id=$1 AND a.machine_id=$2 FOR UPDATE`,
		req.AgentId, machine, int32(web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)).Scan(&project, &path, &role, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(denied)
	}
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return refuse(reason)
	}
	permission, err := importscope.ReadPermission(ctx, tx, project)
	if err != nil {
		return nil, err
	}
	if reason := permission.Refusal(msg.Component); reason != "" {
		return refuse(reason)
	}
	if !s.options.ImportSetup {
		return refuse("Managed import previews are not configured.")
	}
	var sprint, assignment string
	name := msg.Name
	if role == "builder" {
		sprint, assignment, err = builderAssignment(ctx, tx, req.AgentId)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse("A builder needs a claimed, writable import build task in its own worktree.")
		}
		if err != nil {
			return nil, err
		}
		name = builderName(req.AgentId, msg.Name)
	}
	// A status check still works when the machine has gone offline.
	var blocked web.PreviewFailureReason
	var target *link.FolderTarget
	if path == "" {
		blocked = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT
	} else {
		target, err = foldertarget.ForPath(ctx, tx, machine, path)
		if err != nil {
			return nil, err
		}
		if target.GetKind() != link.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
			blocked = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT
		} else if err := s.requireConnected(ctx, tx, machine, true); errors.Is(err, errNotConnected) {
			blocked = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DISCONNECTED
		} else if errors.Is(err, errPreviewRole) {
			return refuse(err.Error())
		} else if err != nil {
			return nil, err
		}
	}

	if assignment != "" {
		if blocked == web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT {
			return refuse(denied)
		}
		existing, err := s.existingBuilder(ctx, tx, req.AgentId, name, assignment, msg)
		if err != nil || existing != nil {
			return existing, err
		}
	} else {
		// Only a unique, unfinished sprint can authorize a replacement team.
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN count(*)=1 THEN min(sp.id) ELSE '' END
 FROM teams t JOIN sprints sp ON sp.id=ANY(t.sprint_ids)
 WHERE t.id=$1 AND t.project_id=$2 AND NOT t.deleted AND sp.project_id=$2 AND sp.phase_id<>'done'`, req.AgentId, project).Scan(&sprint); err != nil {
			return nil, err
		}
	}
	r, err := scanRecord(tx.QueryRow(ctx, "SELECT "+recordColumns+" FROM previews v WHERE v.project_id=$1 AND v.name=$2 FOR UPDATE", project, name))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		id, e := store.NewID()
		if e != nil {
			return nil, e
		}
		r = record{id: id, place: place{projectID: project}, name: name, command: msg.Command, port: int(msg.Port), machineID: machine}
		if err := insertRecord(ctx, tx, r); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case r.private != (assignment != "") || r.command != msg.Command || r.port != int(msg.Port) || r.machineID != machine:
		return refuse(errNameTaken.Error())
	default:
		// Check the launch before transferring its assignment. A refusal commits
		// the transaction, so it must leave the previous owner's launch intact.
		var own, manual, replaced, retiring bool
		var component string
		err = tx.QueryRow(ctx, `SELECT agent_id=$2 AND (checkout=$3 OR checkout=''),owner_started,superseded,team_retiring,component
 FROM import_preview_launches WHERE preview_id=$1`, r.id, req.AgentId, path).Scan(&own, &manual, &replaced, &retiring, &component)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(errNameTaken.Error())
		}
		if err != nil {
			return nil, err
		}
		if component != msg.Component {
			return refuse(errNameTaken.Error())
		}
		if active(r.state) && manual {
			return refuse("The owner started this preview. Choose a different preview name.")
		}
		if active(r.state) && replaced && !retiring {
			return refuse("Another preview replaced this launch. Choose a different preview name.")
		}
		if !own {
			// The former owner must have ended. Never transfer between worktrees,
			// projects, machines or active teams, even for an identical command.
			if sprint == "" {
				return refuse(errNameTaken.Error())
			}
			launch, err := store.NewID()
			if err != nil {
				return nil, err
			}
			result, err := tx.Exec(ctx, `UPDATE import_preview_launches SET agent_id=$1,launch_id=$2
 WHERE preview_id=$3 AND checkout=$4 AND sprint_id=$5
 AND agent_id IN (SELECT id FROM agents WHERE project_id=$6 AND machine_id=$7 AND role='team_lead' AND state IN ('failed','stopped'))`,
				req.AgentId, launch, r.id, path, sprint, project, machine)
			if err != nil {
				return nil, err
			}
			if result.RowsAffected() != 1 {
				return refuse("The preview belongs to another assignment. Use a different name and port.")
			}
		}
		if active(r.state) && retiring {
			if err := s.stopOnMachine(ctx, tx, r); err != nil {
				return nil, err
			}
			return refuse("Studio is stopping this preview. Repeat this call after it stops.")
		}
	}
	source, err := sourceCommit(ctx, tx, project)
	if err != nil {
		return nil, err
	}
	if active(r.state) {
		var shown string
		if err := tx.QueryRow(ctx, "SELECT source_commit FROM import_preview_launches WHERE preview_id=$1", r.id).Scan(&shown); err != nil {
			return nil, err
		}
		if shown != source {
			// The application still runs the code before the last refresh.
			if err := s.stopOnMachine(ctx, tx, r); err != nil {
				return nil, err
			}
			r.error = "This application was started before the import moved to commit " + source + ". Studio is stopping it. Repeat this call to start it from the updated worktree."
		}
		return importStatus(r), nil
	}
	if r.state == stateFailed && !msg.RetryFailed {
		return importStatus(r), nil
	}
	launch, err := store.NewID()
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,sprint_id,source_commit,component,builder_assignment,team_cleanup_at) VALUES ($1,$2,$3,$4,$5,$6,$7,nullif($8,''),CASE WHEN $9 THEN transaction_timestamp() END)
          ON CONFLICT(preview_id) DO UPDATE SET checkout=excluded.checkout,launch_id=excluded.launch_id,sprint_id=excluded.sprint_id,source_commit=excluded.source_commit,superseded=false,owner_started=false,team_retiring=false,team_cleanup_at=excluded.team_cleanup_at`, r.id, req.AgentId, path, launch, sprint, source, msg.Component, assignment, role == "team_lead"); err != nil {
		return nil, err
	}
	r.sprint, r.private = sprint, assignment != ""
	if blocked != 0 {
		r.state, r.reason = stateFailed, blocked
		r.error = failureSentence(blocked, r.port)
		if err := setState(ctx, tx, r, stateFailed, r.error, blocked, false); err != nil {
			return nil, err
		}
	} else {
		if err := s.enqueuePreview(ctx, tx, r, path, target, source, permission.Scope(msg.Component)); err != nil {
			return nil, err
		}
		r.state, r.error = stateStarting, ""
	}
	return importStatus(r), nil
}

func sourceCommit(ctx context.Context, tx *store.Tx, project string) (commit string, err error) {
	err = tx.QueryRow(ctx, "SELECT "+importscope.SourceCommit+" FROM projects p WHERE p.id=$1", project).Scan(&commit)
	return commit, err
}

func importStatus(r record) *link.CallToolResponse {
	result := &link.StartImportPreviewResult{PreviewId: r.id, State: r.state, Diagnostic: r.error, PreviewFailure: r.importFailure()}
	if result.PreviewFailure != nil && result.Diagnostic == "" {
		result.Diagnostic = result.PreviewFailure.Sentence
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_StartImportPreview{StartImportPreview: result}}
}

// A manual restart of an unchanged managed command must use the same
// current assignment. Editing the preview separately removes the grant.
func (s *Service) restartCheckout(ctx context.Context, tx *store.Tx, r record) (string, importscope.PreviewScope, error) {
	var checkout, agent, component string
	err := tx.QueryRow(ctx, "SELECT checkout,agent_id,component FROM import_preview_launches WHERE preview_id=$1", r.id).Scan(&checkout, &agent, &component)
	if errors.Is(err, pgx.ErrNoRows) {
		path, err := checkoutPath(ctx, tx, r)
		return path, importscope.PreviewScope{}, err
	}
	if err != nil {
		return "", importscope.PreviewScope{}, err
	}
	if !s.options.ImportSetup {
		return "", importscope.PreviewScope{}, errNoCheckout
	}
	permission, err := importscope.ReadPermission(ctx, tx, r.place.projectID)
	if err != nil {
		return "", importscope.PreviewScope{}, err
	}
	if permission.Refusal(component) != "" {
		return "", importscope.PreviewScope{}, errNotPermitted
	}
	var assigned bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p
 JOIN agents a ON a.project_id=p.id
 JOIN import_options o ON o.project_id=p.id
 JOIN project_stages ps ON ps.project_id=p.id
 WHERE p.id=$1 AND a.id=$2 AND a.machine_id=$3 AND p.machine_id=$3 AND a.worktree_path=$4
 AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted AND p.import_status=1 AND NOT p.import_end_requested
 AND a.state IN ('idle','working')
 AND ((a.id=p.lead_agent_id AND ps.phase_id IN ('define','import')) OR
 (a.role='team_lead' AND a.started_by_agent_id=p.lead_agent_id AND ps.phase_id='import'
 AND EXISTS(SELECT 1 FROM teams t JOIN sprints sp ON sp.id=ANY(t.sprint_ids) WHERE t.id=a.id AND t.project_id=p.id AND NOT t.deleted AND sp.project_id=p.id AND sp.phase_id<>'done'))))`,
		r.place.projectID, agent, r.machineID, checkout).Scan(&assigned)
	if err != nil {
		return "", importscope.PreviewScope{}, err
	}
	if !assigned {
		return "", importscope.PreviewScope{}, errNoCheckout
	}
	return checkout, permission.Scope(component), nil
}
