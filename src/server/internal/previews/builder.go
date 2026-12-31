package previews

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Recheck the claim, its lead and the private worktree on every page request.
// Changing the claim, session, source revision or owner's selection revokes
// the launch even when the same builder takes another task in the same tree.
func builderAssignment(ctx context.Context, q querier, agent string) (sprint, assignment string, err error) {
	var project, machine, owner, start, branch, path, task, source, selection, policy string
	var event int
	err = q.QueryRow(ctx, `SELECT p.id,a.machine_id,l.id,a.start_id,a.branch,a.worktree_path,
 task.id,task.last_event_number,sp.id,`+importscope.SourceCommit+`,p.import_extras,o.setup_policy
 FROM agents a JOIN projects p ON p.id=a.project_id AND p.machine_id=a.machine_id
 JOIN agents l ON l.id=a.started_by_agent_id AND l.project_id=p.id
 JOIN project_stages ps ON ps.project_id=p.id AND ps.phase_id='import'
 JOIN import_options o ON o.project_id=p.id AND o.setup_policy IN ('prepare','manual')
 JOIN tasks task ON task.holder_agent_id=a.id AND task.project_id=p.id AND task.state='claimed'
 JOIN sprints sp ON sp.id=task.sprint_id AND sp.project_id=p.id AND sp.phase_id IN ('execute','collect')
 WHERE a.id=$1 AND a.role='builder' AND a.state IN ('working','idle') AND a.start_id<>''
 AND a.permission_level<>$2 AND task.kind=$3 AND NOT task.read_only_boundary
 AND a.branch<>'' AND a.worktree_path<>'' AND p.import_request_id IS NOT NULL AND p.import_start_commit IS NOT NULL
 AND NOT p.deleted AND NOT p.archived AND p.import_status=1 AND NOT p.import_end_requested
 AND l.state NOT IN ('stopped','failed')
 AND ((l.id=p.lead_agent_id AND l.role='lead' AND NOT EXISTS (
   SELECT 1 FROM teams t WHERE t.project_id=p.id AND NOT t.deleted AND sp.id=ANY(t.sprint_ids)))
 OR (l.role='team_lead' AND l.started_by_agent_id=p.lead_agent_id AND EXISTS (
   SELECT 1 FROM teams t WHERE t.id=l.id AND t.project_id=p.id AND NOT t.deleted AND sp.id=ANY(t.sprint_ids))))
 AND NOT EXISTS (SELECT 1 FROM agents other WHERE other.id<>a.id AND other.machine_id=a.machine_id
   AND (other.worktree_path=a.worktree_path OR (other.project_id=p.id AND other.branch=a.branch))
   AND other.state NOT IN ('stopped','failed'))
 AND NOT EXISTS (SELECT 1 FROM repository_folders f WHERE f.machine_id=a.machine_id AND f.resolved_path=a.worktree_path)
 AND NOT EXISTS (SELECT 1 FROM tasks other WHERE other.holder_agent_id=a.id AND other.state='claimed' AND other.id<>task.id)`,
		agent, int32(web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY), int32(link.TaskKind_TASK_KIND_BUILD)).
		Scan(&project, &machine, &owner, &start, &branch, &path, &task, &event, &sprint, &source, &selection, &policy)
	if err != nil {
		return "", "", err
	}
	// Budget edits do not revoke an approved preview.
	if selection != "" {
		extras, err := importscope.DecodeExtras(selection)
		if err != nil {
			return "", "", err
		}

		extras.ResourceUsage = ""
		canonical, err := json.Marshal(extras)
		if err != nil {
			return "", "", err
		}
		selection = string(canonical)
	}
	raw, _ := json.Marshal([]any{agent, project, machine, owner, start, branch, path, task, event, sprint, source, selection, policy})
	return sprint, fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

// A private application is available only to its launching builder. It is
// never a drawing source, a review observation or a project-wide failure.
func builderLaunch(ctx context.Context, q querier, id, agent string) (record, Launch, error) {
	r := record{id: id}
	var l Launch
	err := q.QueryRow(ctx, `SELECT v.state,v.port,b.failure_reason,b.sprint_id,b.launch_id,b.source_commit,b.builder_assignment
 FROM previews v JOIN import_preview_launches b ON b.preview_id=v.id
 JOIN agents a ON a.id=b.agent_id AND a.project_id=v.project_id AND a.machine_id=v.machine_id AND a.worktree_path=b.checkout
 WHERE v.id=$1 AND b.agent_id=$2 AND a.state='working' AND NOT b.superseded AND b.builder_assignment IS NOT NULL`, id, agent).
		Scan(&r.state, &r.port, &r.reason, &r.sprint, &l.ID, &l.SourceCommit, &l.Assignment)
	if err != nil {
		return record{}, Launch{}, err
	}
	sprint, key, err := builderAssignment(ctx, q, agent)
	if err == nil && (key != l.Assignment || sprint != r.sprint) {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return record{}, Launch{}, err
	}
	return r, l, nil
}

// Lock the machine before the preview, as a start does. A replacement
// gets another ID, so a stale sweep cannot retire a newer assignment.
// Keep the row until the runner acknowledges the stop, including offline.
func (s *Service) retireBuilder(ctx context.Context, tx *store.Tx, id, machine string) (waiting bool, err error) {
	online, err := s.options.Held(ctx, tx, machine)
	if err != nil {
		return false, err
	}
	r, err := readRecord(ctx, tx, id, true)
	if errors.Is(err, errNoPreview) {
		return false, nil
	}
	if err != nil || !r.private || r.machineID != machine {
		return false, err
	}
	if !active(r.state) {
		_, err = tx.Exec(ctx, "DELETE FROM previews WHERE id=$1", id)
		return false, err
	}
	if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET superseded=true WHERE preview_id=$1", id); err != nil {
		return false, err
	}
	if online {
		err = s.enqueueStop(ctx, tx, r)
	}
	return true, err
}

func (s *Service) sweepImportPreviews(ctx context.Context) error {
	return errors.Join(s.sweepBuilders(ctx), s.sweepTeams(ctx))
}

func (s *Service) sweepBuilders(ctx context.Context) error {
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, `SELECT b.preview_id,v.machine_id,b.agent_id,b.builder_assignment,b.superseded
 FROM import_preview_launches b JOIN previews v ON v.id=b.preview_id
 WHERE b.builder_assignment IS NOT NULL ORDER BY v.machine_id,v.id`)
		if err != nil {
			return err
		}
		type held struct {
			id, machine, agent, key string
			retired                 bool
		}
		all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
			var h held
			err := row.Scan(&h.id, &h.machine, &h.agent, &h.key, &h.retired)
			return h, err
		})
		if err != nil {
			return err
		}
		for _, h := range all {
			_, key, err := builderAssignment(ctx, tx, h.agent)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if !h.retired && key == h.key {
				continue
			}
			if _, err = s.retireBuilder(ctx, tx, h.id, h.machine); err != nil {
				return err
			}
		}
		return nil
	})
}

// RunImportSweep releases idle team previews and private previews whose claims ended.
func (s *Service) RunImportSweep(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	// The browser renews a frame every two minutes. Allow one more minute
	// for a background tab to recover a frame lost at server startup.
	teamsAfter := time.Now().Add(3 * time.Minute)
	if err := s.sweepBuilders(ctx); err != nil && ctx.Err() == nil && report != nil {
		report(err)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			sweep := s.sweepImportPreviews
			if now.Before(teamsAfter) {
				sweep = s.sweepBuilders
			}
			if err := sweep(ctx); err != nil && ctx.Err() == nil && report != nil {
				report(err)
			}
		}
	}
}

// Builders may use the same preview name in independent worktrees.
func builderName(agent, name string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(agent+"\x00"+name)))
}

func (s *Service) existingBuilder(ctx context.Context, tx *store.Tx, agent, name, key string, msg *link.StartImportPreviewRequest) (*link.CallToolResponse, error) {
	var assignment, component string
	var retired bool
	r, err := scanRecord(tx.QueryRow(ctx, `SELECT `+recordColumns+`,b.builder_assignment,b.component,b.superseded
 FROM previews v JOIN import_preview_launches b ON b.preview_id=v.id
 WHERE b.agent_id=$1 AND b.builder_assignment IS NOT NULL`, agent), &assignment, &component, &retired)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !retired && assignment == key && r.name == name && r.command == msg.Command && r.port == int(msg.Port) && component == msg.Component {
		return nil, nil
	}
	if waiting, err := s.retireBuilder(ctx, tx, r.id, r.machineID); err != nil || !waiting {
		return nil, err
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_Refusal{Refusal: &link.ToolRefusal{Kind: link.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: "Studio is stopping the previous private preview. Repeat this call once it stops."}}}, nil
}
