package board

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Use the board, not a count of names in the original proposal. Two approved
// deliverables can have the same title or become ready at different times.
func pendingImportStep(ctx context.Context, q querier, project string) (string, error) {
	var number int
	var id, phase string
	var blocked bool
	err := q.QueryRow(ctx, `SELECT s.number,s.id,s.phase_id,
 EXISTS(SELECT 1 FROM sprints d WHERE d.id=ANY(s.depends_on) AND d.phase_id<>'done') AS blocked
 FROM sprints s WHERE s.project_id=$1 AND s.phase_id<>'done'
 ORDER BY blocked, (s.phase_id='queued') DESC,s.number LIMIT 1`, project).Scan(&number, &id, &phase, &blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if phase == "queued" && !blocked {
		return fmt.Sprintf("Deliverable %d is queued. Call start_worker with role team_lead and sprint_id %s. Use the approved goal for this sprint. Keep completed deliverables intact.", number, id), nil
	}
	return fmt.Sprintf("Deliverable %d is in %s (sprint_id %s). Check its team and any outstanding decisions before delivery.", number, phase, id), nil
}

// ContinueImport runs after a successful lead turn. A cancelled, paused or
// failed turn is never a signal to restart work. One reminder per unfinished
// step prevents a lead that cannot act from billing an endless loop of turns.
func (b *Board) ContinueImport(ctx context.Context, tx *store.Tx, lead string) error {
	var projectID string
	err := tx.QueryRow(ctx, `SELECT p.id FROM projects p JOIN project_stages ps ON ps.project_id=p.id
 JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.lead_agent_id=$1 AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted
 AND ps.phase_id='import' AND ps.end_result_agreed AND a.state='idle'
 AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.project_id=p.id AND r.open)
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id=a.id)
 AND NOT EXISTS (SELECT 1 FROM agents w WHERE w.project_id=p.id AND w.state IN ('starting','working'))`, lead).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	p, found, err := readProject(ctx, tx, projectID)
	if err != nil || !found {
		return err
	}
	stage, found, err := readStage(ctx, tx, projectID)
	if err != nil || !found {
		return err
	}
	w, err := workflow.Kept(ctx, tx, stage.Workflow)
	if err != nil {
		return err
	}
	local := workflow.Phase(w, "delivery")
	if local.GetLane() != webv1.SprintLane_SPRINT_LANE_DONE {
		return nil
	}
	var id, phase string
	var number, revision int
	err = tx.QueryRow(ctx, `SELECT s.id,s.phase_id,s.number,(SELECT count(*) FROM sprint_outputs o WHERE o.sprint_id=s.id)
 FROM sprints s WHERE s.project_id=$1 AND s.phase_id<>'done'
 AND NOT EXISTS(SELECT 1 FROM import_browser_waits bw WHERE bw.sprint_id=s.id AND bw.waiting>0 AND bw.submission=(SELECT max(o.number) FROM sprint_outputs o WHERE o.sprint_id=s.id AND o.phase_id='collect'))
 AND NOT EXISTS(SELECT 1 FROM sprints d WHERE d.id=ANY(s.depends_on) AND d.phase_id<>'done')
 AND NOT EXISTS(SELECT 1 FROM sprint_outputs v WHERE v.sprint_id=s.id AND v.phase_id='verify'
 AND v.number=(SELECT max(last_output.number) FROM sprint_outputs last_output WHERE last_output.sprint_id=s.id)
 AND v.text LIKE $2)
 ORDER BY CASE s.phase_id WHEN 'verify' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END,s.number LIMIT 1`, p.ID, importPaused+"%").Scan(&id, &phase, &number, &revision)
	var next string
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		var unfinished bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM sprints WHERE project_id=$1 AND phase_id<>'done')", p.ID).Scan(&unfinished); err != nil || unfinished {
			return err
		}
		if workflow.Phase(w, "verify") != nil {
			stale, problem, err := staleImport(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			if stale != "" {
				return b.reopenImportReview(ctx, tx, p, stale, w, problem)
			}
		}
		// A lead may have committed the complete setup and ended its turn without
		// moving the project. Run the same verification as an explicit move.
		err = b.moveProject(ctx, tx, p, stage, w, local, output{}, "Studio verified the local import.")
		var refusal *Refusal
		if !errors.As(err, &refusal) {
			return err
		}
		next = "All deliverables passed independent review. Resolve the reported issue on the import branch, then call move_project to delivery. Studio creates the setup file. " + refusal.Sentence
	case err != nil:
		return err
	case phase == "queued":
		next = "Start the next approved team_lead for sprint_id " + id + "."
	case phase == "verify":
		team, err := sprintTeam(ctx, tx, id)
		if err != nil {
			return err
		}
		next = "Integrate the team's work locally. " + importReviewerStart(team)
	case phase == "inventory" || phase == "decompose" || phase == "execute":
		next = "Check the assigned team for sprint_id " + id + ". Resume its " + phase + " phase. " + workflow.Phase(w, phase).GetSteps()
	case phase == "collect":
		if paused, err := importReviewPause(ctx, tx, id, w, ""); err != nil || paused {
			return err
		}
		next = "Check the team for sprint_id " + id + ". Resolve any blocker and have it submit its evidence with move_sprint to verify."
	default:
		return nil
	}
	message := fmt.Sprintf("Continue the approved import. %s Reuse prior decisions and permissions. Ask only if genuinely blocked. [Import step %d.%d]", next, number, revision)
	var sent bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM thread_items WHERE agent_id=$1 AND text=$2)`, lead, message).Scan(&sent); err != nil || sent {
		return err
	}
	return b.tellProjectLead(ctx, tx, p, message)
}
