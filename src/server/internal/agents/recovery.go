package agents

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The budget belongs to the assignment, not the process. Neither a server
// restart nor the failure of a replacement creates another budget.
const recoveryWork = `
SELECT coalesce(a.machine_id,p.machine_id) AS machine_id, s.id AS sprint,
 p.lead_agent_id AS project_lead, t.id AS task, t.title AS title,
 coalesce(a.id,'') AS worker, coalesce(e.number,0) AS revision,
 coalesce(r.notified,false) AS notified, 'task' AS kind
 FROM tasks t JOIN sprints s ON s.id=t.sprint_id JOIN projects p ON p.id=s.project_id
 LEFT JOIN agents a ON a.id=t.holder_agent_id
 LEFT JOIN task_events e ON e.task_id=t.id AND e.number=(
 SELECT max(ev.number) FROM task_events ev WHERE ev.task_id=t.id AND ev.kind IN (3,4,8))
 LEFT JOIN task_filing_reminders r ON r.task_id=t.id AND r.event_number=e.number
 WHERE s.phase_id NOT IN ('paused','done','queued')
 AND ((t.state='claimed' AND (a.state IN ('failed','stopped')
 OR (a.state='idle' AND r.task_id IS NOT NULL AND a.last_turn>=r.reminder_turn)))
 OR (t.state='queued' AND t.kind=3
 AND (t.subject_task_id IS NULL OR EXISTS(SELECT 1 FROM tasks x WHERE x.id=t.subject_task_id AND x.state='review'))
 AND NOT EXISTS(SELECT 1 FROM tasks d WHERE d.id=ANY(t.depends_on) AND d.state<>'done')
 AND NOT EXISTS(SELECT 1 FROM tasks c WHERE c.sprint_id=t.sprint_id AND c.state='claimed' AND c.files && t.files)))
UNION ALL
SELECT coalesce(a.machine_id,p.machine_id),s.id,p.lead_agent_id,'',s.name,
 coalesce(a.id,''),o.number,false,'review'
 FROM sprints s JOIN projects p ON p.id=s.project_id
 JOIN sprint_outputs o ON o.sprint_id=s.id AND o.number=(
 SELECT max(x.number) FROM sprint_outputs x WHERE x.sprint_id=s.id AND x.phase_id='collect')
 LEFT JOIN import_reviews r ON r.sprint_id=s.id AND r.submission=o.number
 LEFT JOIN agents a ON a.id=r.worker_id
 WHERE p.import_request_id IS NOT NULL AND s.phase_id='verify'
 AND (a.id IS NULL OR a.state IN ('failed','stopped','idle'))
 AND NOT EXISTS(SELECT 1 FROM import_browser_waits w WHERE w.sprint_id=s.id AND w.submission=o.number AND w.waiting>0)
UNION ALL
SELECT a.machine_id,s.id,p.lead_agent_id,'',s.name,a.id,
 (SELECT count(*) FROM sprint_outputs o WHERE o.sprint_id=s.id),false,'lead'
 FROM sprints s JOIN projects p ON p.id=s.project_id
 LEFT JOIN teams tm ON s.id=ANY(tm.sprint_ids) AND NOT tm.deleted
 JOIN agents a ON a.id=coalesce(tm.id,p.lead_agent_id)
 WHERE s.phase_id NOT IN ('paused','done','queued','verify','inventory')
 AND a.state IN ('idle','failed','stopped') AND a.failure_reason IS DISTINCT FROM 'account_unreadable'
 AND NOT EXISTS(SELECT 1 FROM tasks t WHERE t.sprint_id=s.id
   AND (t.state IN ('claimed','blocked','review') OR (t.state='queued' AND t.kind=3)))
 AND (EXISTS(SELECT 1 FROM tasks t WHERE t.sprint_id=s.id)
   OR (tm.id IS NOT NULL AND a.state IN ('failed','stopped')))
 AND NOT EXISTS(SELECT 1 FROM agents child WHERE child.started_by_agent_id=a.id AND child.state IN ('starting','working'))
 AND NOT EXISTS(SELECT 1 FROM sprints d WHERE d.id=ANY(s.depends_on) AND d.phase_id<>'done')
UNION ALL
SELECT a.machine_id,'',p.lead_agent_id,'',a.name,a.id,0,false,'start'
 FROM agents a JOIN projects p ON p.id=a.project_id
 WHERE a.state='failed' AND a.failure_before_start AND a.failure_reason='account_unreadable'
 AND a.chat_id IS NULL AND a.role<>'explorer' AND NOT EXISTS(SELECT 1 FROM tasks t WHERE t.holder_agent_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM task_events e WHERE e.agent_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM import_reviews i WHERE i.worker_id=a.id)
 AND NOT EXISTS(SELECT 1 FROM sprints s WHERE s.project_id=p.id AND s.phase_id='paused')
`

type stalledWork struct {
	Machine, Sprint, ProjectLead, Task, Title, Worker string
	Revision                                          int
	Notified                                          bool
	Kind                                              string
}

func (w stalledWork) key() string {
	id := w.Task
	if w.Kind == "start" {
		id = w.Worker
	}
	if id == "" {
		id = w.Sprint
	}
	return fmt.Sprintf("%s/%s/%d", w.Kind, id, w.Revision)
}

func (s *Service) superviseWork(ctx context.Context, tx *store.Tx, machine string, now time.Time) error {
	rows, err := tx.Query(ctx, "SELECT * FROM ("+recoveryWork+") candidates WHERE machine_id=$1 ORDER BY sprint,task", machine)
	if err != nil {
		return err
	}
	work, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stalledWork])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "work recovery", work, stalledWork.key, func(tx *store.Tx, w stalledWork) error {
		return s.recoverWork(ctx, tx, w, now)
	})
}

// Recheck the people, requests and processes involved before every step.
// A process that still holds its checkout may still be writing.
func (s *Service) recoveryWait(ctx context.Context, tx *store.Tx, sprint, worker string) (bool, error) {
	var lead, team string
	err := tx.QueryRow(ctx, `SELECT p.lead_agent_id,coalesce((SELECT id FROM teams WHERE NOT deleted AND s.id=ANY(sprint_ids) LIMIT 1),'')
 FROM projects p LEFT JOIN sprints s ON s.project_id=p.id AND s.id=$1
 WHERE (($1<>'' AND s.phase_id NOT IN ('paused','done','queued')) OR
 ($1='' AND EXISTS(SELECT 1 FROM agents a WHERE a.id=$2 AND a.project_id=p.id))) AND NOT p.deleted AND NOT p.archived
 AND (p.import_request_id IS NULL OR (p.import_status=1 AND NOT p.import_end_requested
 AND EXISTS(SELECT 1 FROM project_stages ps WHERE ps.project_id=p.id AND ps.phase_id='import' AND ps.end_result_agreed)))
 AND NOT EXISTS(SELECT 1 FROM requests r WHERE r.project_id=p.id AND r.open)
 AND NOT EXISTS(SELECT 1 FROM posts b WHERE b.project_id=p.id AND b.to_owner AND b.status=2 AND NOT b.purged)
 FOR SHARE OF p`, sprint, worker).Scan(&lead, &team)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if sprint != "" {
		if paused, err := board.ReviewOnHold(ctx, tx, sprint); err != nil || paused {
			return paused, err
		}
	}
	ids := []string{lead}
	if team != "" {
		ids = append(ids, team)
	}
	if worker != "" {
		ids = append(ids, worker)
	}
	var blocked bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents a WHERE a.id=ANY($1) AND (
 a.owner_stopped_start=a.start_id OR a.cancel_requested_turn=a.last_turn
 OR a.resume_mark IS NOT NULL OR a.handoff_mode IS NOT NULL OR a.sign_in_renewal='stopping'
 OR a.usage_hold_until>clock_timestamp() OR a.failure_reason IN ('quota_exhausted','account_blocked')
 OR (a.state IN ('failed','stopped') AND a.holds_folder)
 OR EXISTS(SELECT 1 FROM agent_stop_intents i WHERE i.agent_id=a.id AND i.start_id=a.start_id)
 OR EXISTS(SELECT 1 FROM thread_items i WHERE i.agent_id=a.id AND i.turn=a.last_turn AND (i.note_kind=3 OR (i.note_kind=1 AND a.role IN ('lead','team_lead'))))
 OR EXISTS(SELECT 1 FROM agent_waiting_messages m WHERE m.agent_id=a.id AND m.usage_held AND NOT m.dispatched)
 ))`, ids).Scan(&blocked)
	if err != nil || blocked {
		return blocked, err
	}
	return s.recoveryAgentWaits(ctx, tx, ids)
}

func (s *Service) recoveryAgentWaits(ctx context.Context, tx *store.Tx, ids []string) (bool, error) {
	waits, err := s.waitsOf(ctx, tx, ids, ids)
	if err != nil || len(waits) > 0 {
		return true, err
	}
	for _, id := range ids {
		if held, err := s.accountOutOfUsage(ctx, tx, id); err != nil || held {
			return held, err
		}
		for _, pending := range s.stallHooks().PendingRuns {
			if wait, err := pending(ctx, tx, id); err != nil || wait {
				return wait, err
			}
		}
	}
	return false, nil
}

const (
	tryReplacement = iota
	tellTeam
	tellProject
	askOwner
	reported
)

type recovery struct {
	Step         int
	Due          time.Time
	Cause, Tried string
}

func (s *Service) recoverWork(ctx context.Context, tx *store.Tx, w stalledWork, now time.Time) error {
	key := w.key()
	var r recovery
	err := tx.QueryRow(ctx, `SELECT step,due_at,cause,tried FROM work_recoveries WHERE work_key=$1 FOR UPDATE`, key).Scan(&r.Step, &r.Due, &r.Cause, &r.Tried)
	fresh := errors.Is(err, pgx.ErrNoRows)
	if !fresh && (err != nil || r.Step == reported || now.Before(r.Due)) {
		return err
	}
	if wait, err := s.recoveryWait(ctx, tx, w.Sprint, w.Worker); err != nil || wait {
		return err
	}

	if w.Sprint != "" {
		var open bool
		err := tx.QueryRow(ctx, "SELECT true FROM sprints WHERE id=$1 AND phase_id NOT IN ('paused','done','queued') FOR SHARE", w.Sprint).Scan(&open)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if w.Task != "" {
		var current bool
		err := tx.QueryRow(ctx, `SELECT true FROM tasks WHERE id=$1 AND sprint_id=$2 AND coalesce(holder_agent_id,'')=$3
 AND ((state='claimed' AND $3<>'') OR (state='queued' AND $3=''))
 AND coalesce((SELECT max(number) FROM task_events WHERE task_id=$1 AND kind IN (3,4,8)),0)=$4
 FOR UPDATE SKIP LOCKED`, w.Task, w.Sprint, w.Worker, w.Revision).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	var reason, detail, state, start string
	var replace bool
	if w.Worker != "" {
		err := tx.QueryRow(ctx, `SELECT a.state,coalesce(a.failure_reason,''),coalesce(a.start_id,''),
 coalesce((SELECT i.note_subject FROM thread_items i WHERE i.agent_id=a.id AND i.turn=a.last_turn AND i.note_kind IN (5,14) ORDER BY i.number DESC LIMIT 1),''),
 a.failure_before_start AND a.run_id IS NULL AND a.session_id IS NULL AND a.last_output_at IS NULL
 AND a.last_answer_turn IS NULL AND NOT a.holds_folder AND a.start_id IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM thread_items i WHERE i.agent_id=a.id AND i.kind IN ('agent','tools'))
 FROM agents a WHERE a.id=$1 AND a.machine_id=$2 AND a.state IN ('failed','stopped','idle')
 FOR UPDATE SKIP LOCKED`, w.Worker, w.Machine).Scan(&state, &reason, &start, &detail, &replace)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if fresh {
		switch {
		case w.Worker == "":
			r.Cause = "The review has no reviewer."
		case detail != "":
			r.Cause, _ = AnswerPreview(detail, 384)
		case state == "idle" && w.Kind == "lead":
			r.Cause = "The lead is idle and the sprint is unfinished."
		case state == "idle":
			r.Cause = "The agent did not file a result."
		case state == "stopped":
			r.Cause = "The agent stopped before filing a result."
		default:
			r.Cause = FailureSentence(reason)
		}
		_, err = tx.Exec(ctx, `INSERT INTO work_recoveries(work_key,step,due_at,cause,tried) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, key, r.Step, now.Add(time.Minute), r.Cause, r.Tried)
		return err
	}
	team, err := board.ActiveSprintLead(ctx, tx, w.Sprint)
	if err != nil {
		return err
	}
	if w.Notified && r.Step < tellProject {
		r.Step = tellProject
		r.Tried += " Studio reminded the holder and notified the sprint lead."
	}
	if team == w.ProjectLead && w.Notified {
		r.Step = askOwner
	}
	save := func(next int) error {
		_, err := tx.Exec(ctx, "UPDATE work_recoveries SET step=$2,due_at=$3,tried=$4,work_key=$5 WHERE work_key=$1", key, next, now.Add(2*time.Minute), r.Tried, w.key())
		return err
	}
	if r.Step == tryReplacement {
		// A changed account or rejected permission needs a decision. Only retry
		// a launch for which no writer or output ever existed.
		if replace && w.Kind != "lead" && reason != "account_changed" && reason != "signed_out" && reason != "choice_refused" {
			err := tx.Savepoint(ctx, func(child *store.Tx) error {
				return s.replaceLaunch(ctx, child, &w, start)
			})
			if err == nil {
				r.Tried += " Studio started one replacement."
				return save(tellTeam)
			}
			if !failsAlone(ctx, err) {
				return err
			}
			why, _ := AnswerPreview(whyNotStarted(ctx, err), 320)
			r.Tried += " Studio could not start a replacement. " + why
		} else if w.Worker != "" && w.Kind == "task" && state == "idle" {
			r.Tried += " Studio reminded the holder."
		}
		r.Step = tellTeam
		if err := save(tellTeam); err != nil {
			return err
		}
	}
	if r.Step == tellTeam && (team == "" || team == w.ProjectLead) {
		if team == "" && w.Sprint != "" && w.Worker != w.ProjectLead {
			r.Tried += " The team lead was unavailable."
		}
		r.Step = tellProject
	}
	if r.Step == tellTeam || r.Step == tellProject {
		target, label := team, "team lead"
		if r.Step == tellProject {
			target, label = w.ProjectLead, "project lead"
		}
		var status string
		if err := tx.QueryRow(ctx, "SELECT state FROM agents WHERE id=$1", target).Scan(&status); err != nil {
			return err
		}
		if status == "starting" || status == "working" {
			return nil
		}
		if status == "failed" || status == "stopped" {
			r.Tried += " The " + label + " was unavailable."
		} else {
			text := w.description() + r.Cause + r.Tried + " Check the current assignment and continue the unfinished work."
			if w.Worker != "" && w.Worker != target {
				err = s.WorkerBoard.WorkerEvent(ctx, tx, w.Worker, target, w.Task, "supervisor/"+key+"/"+target, text, linkv1.PostKind_POST_KIND_BLOCKED)
			} else {
				err = s.SendNotice(ctx, tx, w.Machine, target, target, text)
			}
			if err != nil {
				return err
			}
			r.Tried += " Studio tried to notify the " + label + "."
		}
		return save(r.Step + 1)
	}
	var machine, status string
	if err := tx.QueryRow(ctx, "SELECT machine_id,state FROM agents WHERE id=$1", w.ProjectLead).Scan(&machine, &status); err != nil {
		return err
	}
	if status == "working" || status == "starting" {
		return nil
	}
	if machine != w.Machine {
		if _, err := s.registry.TryLock(ctx, tx, machine); err != nil {
			return err
		}
	}
	req := &linkv1.AskOwnerRequest{Question: w.description() + r.Cause + r.Tried + " How should Studio continue?"}
	if w.Task != "" {
		req.TaskId = &w.Task
	}
	if _, err := s.requests.AskOwner(ctx, tx, machine, w.ProjectLead, req); err != nil {
		return err
	}
	return save(reported)
}

func (w stalledWork) description() string {
	if w.Kind == "start" {
		return fmt.Sprintf("Agent %s (%s) could not start. ", w.Title, w.Worker)
	}
	if w.Task != "" {
		return fmt.Sprintf("Task %s (%s) is stalled. ", w.Title, w.Task)
	}
	return fmt.Sprintf("Sprint %s (%s) is stalled. ", w.Title, w.Sprint)
}

func (s *Service) replaceLaunch(ctx context.Context, tx *store.Tx, w *stalledWork, start string) error {
	var ownerDefault bool
	if err := tx.QueryRow(ctx, "SELECT owner_harness_default FROM agents WHERE id=$1", w.Worker).Scan(&ownerDefault); err != nil {
		return err
	}
	if s.modelPolicy != nil && !ownerDefault {
		previous, err := s.resumeSelection(ctx, tx, w.Worker, start, true)
		if err != nil {
			return err
		}
		resolution := previous.GetRequested()
		if resolution.TaskId != w.Task || resolution.UserModelGrantId != "" || resolution.ReviewExceptionGrantId != "" || previous.ModelDiscrepancy || len(previous.Observations) > 0 {
			return modelpolicy.ErrAssignment
		}
	}
	if err := s.checkMachineCapacity(ctx, tx, w.Machine); err != nil {
		return err
	}
	req := resumeRequest{automatic: true, replacement: true}
	revision := w.Revision
	if w.Task != "" {
		// A private review must begin at the submitted revision.
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN a.role='reviewer' AND a.branch IS NOT NULL AND a.worktree_path IS NULL
 THEN coalesce(subject.commit,subject.head_commit,'') ELSE '' END
 FROM tasks t JOIN agents a ON a.id=t.holder_agent_id LEFT JOIN tasks subject ON subject.id=t.subject_task_id
 WHERE t.id=$1 AND a.id=$2`, w.Task, w.Worker).Scan(&req.reviewStartPoint); err != nil {
			return err
		}
		var err error
		revision, err = board.ReplaceFailedClaim(ctx, tx, w.Task, w.Worker, start)
		if err != nil {
			return err
		}
	}
	_, err := s.resumeLocked(ctx, tx, w.Machine, w.Worker, req)
	if err == nil {
		w.Revision = revision
	}
	return err
}
