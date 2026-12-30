package board

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Use the board, not a count of names in the original proposal. Two approved
// deliverables can have the same title or become ready at different times.
func pendingImportStep(ctx context.Context, q querier, project string) (string, error) {
	text, _, err := pendingImportAction(ctx, q, project)
	return text, err
}

// Pending work blocks delivery, but only a newly available assignment
// calls for a lead turn. A different team may already be doing the rest.
func pendingImportAction(ctx context.Context, q querier, project string) (text, queued string, err error) {
	var number int
	var id, phase string
	var blocked bool
	err = q.QueryRow(ctx, `SELECT s.number,s.id,s.phase_id,
 EXISTS(SELECT 1 FROM sprints d WHERE d.id=ANY(s.depends_on) AND d.phase_id<>'done') AS blocked
 FROM sprints s WHERE s.project_id=$1 AND s.phase_id<>'done'
 ORDER BY blocked, (s.phase_id='queued') DESC,s.number LIMIT 1`, project).Scan(&number, &id, &phase, &blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	title, err := importTitle(ctx, q, project, number)
	if err != nil {
		return "", "", err
	}
	if phase == "queued" && !blocked {
		return fmt.Sprintf("Deliverable %d. %s is queued. Call start_worker with role team_lead and sprint_id %s. Use the approved goal for this sprint. Keep completed deliverables intact.", number, title, id), id, nil
	}
	return fmt.Sprintf("Deliverable %d. %s is in %s (sprint_id %s). Wait for this deliverable before delivery.", number, title, phase, id), "", nil
}

// ContinueImport runs after a successful lead turn. A cancelled, paused or
// failed turn is never a signal to restart work. An open question of the project
// stops it. One reminder per unfinished
// step prevents a lead that cannot act from billing an endless loop of turns.
func (b *Board) ContinueImport(ctx context.Context, tx *store.Tx, lead string) error {
	var projectID string
	err := tx.QueryRow(ctx, `SELECT p.id FROM projects p JOIN project_stages ps ON ps.project_id=p.id
 JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.lead_agent_id=$1 AND p.import_status=$2 AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted
 AND ps.phase_id='import' AND ps.end_result_agreed AND a.state='idle'
 AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.project_id=p.id AND r.open)
 AND NOT EXISTS (SELECT 1 FROM posts WHERE project_id=p.id AND author_agent_id=a.id AND status=2 AND NOT purged)
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id=a.id)
 AND NOT EXISTS (SELECT 1 FROM agents w WHERE w.project_id=p.id AND w.state IN ('starting','working'))`, lead, int32(webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS)).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// The list will send its own completion notice. Do not start another
	// final pass between its submission and its first check.
	if b.UIListPending != nil {
		if waiting, e := b.UIListPending(ctx, tx, []string{lead}); e != nil || waiting {
			return e
		}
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
 FROM sprints s WHERE s.project_id=$1 AND s.phase_id NOT IN ('done','paused')
 AND (s.phase_id IN ('queued','verify') OR NOT EXISTS (
 SELECT 1 FROM teams t WHERE s.id=ANY(t.sprint_ids) AND NOT t.deleted))
 AND NOT EXISTS(SELECT 1 FROM import_reviews r WHERE r.sprint_id=s.id)
 AND NOT EXISTS(SELECT 1 FROM import_browser_waits bw WHERE bw.sprint_id=s.id AND bw.waiting>0 AND bw.submission=(SELECT max(o.number) FROM sprint_outputs o WHERE o.sprint_id=s.id AND o.phase_id='collect'))
 AND NOT EXISTS(SELECT 1 FROM sprints d WHERE d.id=ANY(s.depends_on) AND d.phase_id<>'done')
 AND NOT EXISTS(SELECT 1 FROM work_waits ww WHERE ww.sprint_id=s.id AND ww.task_id='' AND `+OpenWait+`)
 AND NOT EXISTS(SELECT 1 FROM sprint_outputs v WHERE v.sprint_id=s.id AND v.phase_id='verify'
 AND v.number=(SELECT max(last_output.number) FROM sprint_outputs last_output WHERE last_output.sprint_id=s.id)
 AND (v.text LIKE $2 OR v.text LIKE $3))
 ORDER BY CASE s.phase_id WHEN 'verify' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END,s.number LIMIT 1`, p.ID, importPaused+"%", verificationHold+"%").Scan(&id, &phase, &number, &revision)
	if err == nil {
		var assigned bool
		if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM posts WHERE project_id=$1 AND event_key=$2)`, p.ID, importStepKey(id, phase, revision)).Scan(&assigned); e != nil || assigned {
			return e
		}
	}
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
		// On refresh the lead still has to reconcile the guide with the
		// map. An idle turn (even the map notification) is not that signal.
		base, waiting, err := pendingImportRefresh(ctx, tx, p.ID)
		if err != nil || waiting {
			return err
		}
		if base != "" {
			merged, missing, err := mergedImportBase(ctx, tx, p.ID)
			if err != nil || missing != "" {
				return err
			}
			if merged != "" {
				next = "In the import worktree, " + integrateMerge(merged) + " Then call move_project to delivery. Do not ask the owner for Git work."
				break
			}
			next = "Reconcile the guide with the refreshed map at " + base + ", then call move_project to delivery. Do not ask the owner for Git work."
			break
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
		next = "Start a replacement team for sprint_id " + id + ". Resume its " + phase + " phase. " + workflow.Phase(w, phase).GetSteps()
	case phase == "collect":
		if paused, err := importReviewPause(ctx, tx, id, w, ""); err != nil || paused {
			return err
		}
		next = "Start a replacement team for sprint_id " + id + ". Resolve any blocker and have it submit its evidence with move_sprint to verify."
	default:
		return nil
	}
	if id != "" {
		title, err := importTitle(ctx, tx, p.ID, number)
		if err != nil {
			return err
		}
		next = fmt.Sprintf("Deliverable %d. %s. %s", number, title, next)
	}
	message := fmt.Sprintf("Continue the approved import. %s Reuse prior decisions and permissions. Ask only if genuinely blocked. [Import step %d.%d]", next, number, revision)
	var sent bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM thread_items WHERE agent_id=$1 AND text=$2)`, lead, message).Scan(&sent); err != nil || sent {
		return err
	}
	return b.tellProjectLead(ctx, tx, p, message)
}

// Import steps share a key with ContinueImport. A finished turn cannot
// repeat a submission that has already reached the responsible lead.
func importStepKey(id, phase string, revision int) string {
	return fmt.Sprintf("import/%s/%s/%d", id, phase, revision)
}

func (b *Board) importHandoff(ctx context.Context, tx *store.Tx, p project, sprint, phase, actor, to, text string) error {
	if actor == "" || actor == to {
		if to == p.LeadID {
			return b.tellProjectLead(ctx, tx, p, text)
		}
		return b.tellSprintLead(ctx, tx, p, sprint, text)
	}
	var revision int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM sprint_outputs WHERE sprint_id=$1", sprint).Scan(&revision); err != nil {
		return err
	}
	if phase == "verify" {
		// The same team and reviewer can handle several revisions.
		// Leave the submission and attempt visible even for identical evidence.
		text = fmt.Sprintf("Verification for sprint %s, revision %d. %s", sprint, revision, text)
	}
	return b.WorkerEvent(ctx, tx, actor, to, "", importStepKey(sprint, phase, revision), text, linkv1.PostKind_POST_KIND_HANDOFF)
}

// A delayed action expires as soon as a later transition takes its
// place. Receipts and board history survive that transition.
func pendingWorkflowDelivery(ctx context.Context, q querier, p postRow) (bool, error) {
	key := deref(p.EventKey)
	if strings.HasPrefix(key, "import/") {
		fields := strings.Split(key, "/")
		if len(fields) != 4 {
			return false, nil
		}
		var phase string
		var revision int
		err := q.QueryRow(ctx, `SELECT s.phase_id,(SELECT count(*) FROM sprint_outputs WHERE sprint_id=s.id)
 FROM sprints s JOIN project_stages ps ON ps.project_id=s.project_id
 WHERE s.id=$1 AND ps.phase_id='import'
 AND NOT EXISTS(SELECT 1 FROM import_reviews WHERE sprint_id=s.id)
 AND NOT EXISTS(SELECT 1 FROM import_browser_waits WHERE sprint_id=s.id AND waiting>0)`, fields[1]).Scan(&phase, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return key == importStepKey(fields[1], phase, revision), err
	}
	if strings.HasPrefix(key, "supervisor/task/") || strings.HasPrefix(key, "unfiled/") {
		// A queued repair belongs only to the original, still open claim.
		var event int
		var sprint string
		err := q.QueryRow(ctx, `SELECT s.id,coalesce((SELECT max(e.number) FROM task_events e
 WHERE e.task_id=t.id AND e.kind IN (3,4,8)),0)
 FROM tasks t JOIN sprints s ON s.id=t.sprint_id JOIN agents a ON a.id=t.holder_agent_id
 WHERE t.id=$1 AND t.state='claimed' AND a.id=$2 AND s.phase_id NOT IN ('paused','done','queued')
 AND a.owner_stopped_start IS DISTINCT FROM a.start_id AND a.cancel_requested_turn IS DISTINCT FROM a.last_turn`, deref(p.TaskID), deref(p.Author)).Scan(&sprint, &event)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if held, err := ReviewOnHold(ctx, q, sprint); held || err != nil {
			return false, err
		}
		id := fmt.Sprintf("%s/%d", deref(p.TaskID), event)
		return key == "unfiled/"+id || key == "supervisor/task/"+id+"/"+p.ToAgents[0], nil
	}
	if strings.HasPrefix(key, "task/") {
		return pendingTaskDelivery(ctx, q, p)
	}
	return true, nil
}

// The project lead only has to intervene if a replacement is needed.
func repairTeam(ctx context.Context, q querier, p project, sprint string) (string, error) {
	team, err := sprintTeam(ctx, q, sprint)
	if err != nil || team == "" || team == p.LeadID {
		return "", err
	}
	var active bool
	if err = q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE id=$1 AND (state NOT IN ('stopped','failed') OR resume_mark IS NOT NULL))", team).Scan(&active); err != nil || !active {
		return "", err
	}
	return team, nil
}
