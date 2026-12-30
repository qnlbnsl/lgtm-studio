package agents

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The startup and periodic sweeps use the same evidence. A finished turn sets
// last_answer_turn even if it produced no text. A cancelled turn leaves a note.
// A worker can claim a task during its turn, but a fresh assignment must not
// be mistaken for an unanswered task from an earlier turn.
// A review returning a claimed task starts a new assignment. Questions and
// handoffs can omit the task, so only count posts since that assignment.
// A delivery failure (note 8) counts only for the reminder itself. An idle
// seat with no turn result at all gets one minute to receive the assignment.
const unfiledWork = `
 FROM tasks t JOIN agents a ON a.id = t.holder_agent_id
 JOIN sprints sp ON sp.id=t.sprint_id AND sp.phase_id NOT IN ('paused','done')
 JOIN projects p ON p.id=t.project_id AND NOT p.deleted AND NOT p.archived
 AND (p.import_request_id IS NULL OR (p.import_status=1 AND NOT p.import_end_requested))
 JOIN task_events e ON e.task_id = t.id AND e.number = (
    SELECT max(ev.number) FROM task_events ev WHERE ev.task_id = t.id AND ev.kind IN (3, 4, 8))
 LEFT JOIN task_filing_reminders r ON r.task_id = t.id AND r.event_number = e.number
 WHERE t.state = 'claimed' AND a.owner_stopped_start IS DISTINCT FROM a.start_id AND a.state = 'idle' AND a.started_by_agent_id IS NOT NULL
 AND a.start_id IS NOT NULL AND a.active_turn IS NULL AND a.chat_id IS NULL AND a.handoff_mode IS NULL
 AND (r.task_id IS NULL OR (NOT r.notified AND a.last_turn >= r.reminder_turn))
 AND (
   (r.task_id IS NULL AND e.at <= COALESCE($1::timestamptz,statement_timestamp()) - interval '1 minute'
    AND a.last_answer_turn IS NULL AND a.last_output_at IS NULL
    AND NOT EXISTS(SELECT 1 FROM thread_items i WHERE i.agent_id=a.id AND i.turn=a.last_turn
        AND i.kind='note' AND i.note_kind IN (1,2,3,4,6)))
 OR ((e.kind = 3 OR a.last_output_at >= e.at OR EXISTS (
    SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
    AND coalesce(i.turn_opened_at, i.began_at) >= e.at))
 AND (a.last_answer_turn = a.last_turn OR EXISTS (
    SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn AND i.kind = 'note'
    AND (i.note_kind IN (1,5) OR (i.note_kind = 8 AND i.turn = r.reminder_turn))))
 ))
 AND a.cancel_requested_turn IS DISTINCT FROM a.last_turn
 AND NOT EXISTS (SELECT 1 FROM posts p WHERE p.author_agent_id = a.id AND p.sent_at >= e.at AND NOT p.purged
    AND (p.status = 2 OR (p.woke AND p.action_required AND p.event_key IS NULL
        AND p.sent_at > COALESCE($1::timestamptz, statement_timestamp()) - interval '15 minutes'
        AND NOT EXISTS (SELECT 1 FROM posts reply WHERE reply.reply_to_post_id = p.id AND reply.author_agent_id = ANY(p.to_agent_ids)))))
 AND NOT EXISTS (SELECT 1 FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id)
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_messages m WHERE m.agent_id = a.id AND NOT m.dispatched)
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id = a.id)`

type unfiledTask struct {
	Worker, Sprint, Name, Harness, SignIn, Task, Title string
	Event                                              int32
	Turn                                               int64
	Cancelled, RefusedLocally, Reminded                bool
}

// The machine lock serializes the decision with turn ends and delivery. Each
// reminder or notice commits together with its assignment record.
func (s *Service) watchUnfiled(ctx context.Context, tx *store.Tx, machine string, checkedAt time.Time) error {
	if s.WorkerBoard == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT a.id, t.sprint_id, a.name, a.harness, coalesce(a.sign_in_id,''), t.id, t.title,
 e.number, a.last_turn,
    EXISTS (SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
        AND i.kind = 'note' AND i.note_kind = 1),
    EXISTS (SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
        AND i.kind = 'note' AND i.note_kind = $2), r.task_id IS NOT NULL`+unfiledWork+` AND a.machine_id = $3 ORDER BY t.id`,
		checkedAt, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED), machine)
	if err != nil {
		return err
	}
	tasks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[unfiledTask])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "unfiled task", tasks, func(t unfiledTask) string { return t.Task }, func(tx *store.Tx, t unfiledTask) error {
		var wait bool
		var err error
		work := stalledWork{Kind: "task", Sprint: t.Sprint, Task: t.Task, Worker: t.Worker}
		supervised := s.requests.Supervised
		if supervised {
			if t.Reminded {
				return nil
			}
			if wait, err = s.waitsOnPurpose(ctx, tx, work, checkedAt); err == nil && !wait {
				wait, err = s.recoveryWait(ctx, tx, work, checkedAt)
			}
		} else {
			wait, err = s.recoveryAgentWaits(ctx, tx, []string{t.Worker}, []string{t.Worker})
		}
		if err != nil || wait {
			return err
		}
		var budget recovery
		if supervised {
			if err := s.loadBudget(ctx, tx, work, &budget); err != nil || budget.Attempts >= recoveryLimit {
				return err
			}
		} else if t.Cancelled && !t.RefusedLocally {
			if wait, err := s.personCancelled(ctx, tx, t.Worker, t.Turn); err != nil || wait {
				return err
			}
		}
		standing, err := s.startStanding(ctx, tx, machine, t.Harness, t.SignIn)
		if err != nil || standing.Refused != "" {
			return err
		}
		if t.Reminded {
			lead, err := board.ActiveSprintLead(ctx, tx, t.Sprint)
			if err != nil || lead == "" {
				return err
			}
			key := fmt.Sprintf("unfiled/%s/%d", t.Task, t.Event)
			text := fmt.Sprintf("%s (%s) still holds task %s (%s) after a reminder. Use read_worker to read the last answer, if any, and help or replace the worker.", t.Name, t.Worker, t.Title, t.Task)
			if err := s.WorkerBoard.WorkerEvent(ctx, tx, t.Worker, lead, t.Task, key, text, linkv1.PostKind_POST_KIND_BLOCKED); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE task_filing_reminders SET notified=true WHERE task_id=$1 AND event_number=$2", t.Task, t.Event)
			return err
		}
		text := fmt.Sprintf("You still hold task %s (%s). Call finish_task now to file your result or report what blocks you. Even at Read only and in plan mode, filing changes Studio records and leaves the checkout unchanged.", t.Title, t.Task)
		sent, err := s.deliverProbe(ctx, tx, machine, t.Worker, MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO}, text)
		if noticeWaits(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if supervised {
			if _, err := tx.Exec(ctx, "UPDATE work_recovery_budgets SET attempts=attempts+1,tried=$2,reminder_revision=$3 WHERE work_id=$1", work.id(), budget.Tried|reminded, t.Event); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "INSERT INTO task_filing_reminders(task_id,event_number,reminder_turn) VALUES($1,$2,$3)", t.Task, t.Event, int64(sent.Turn))
		return err
	})
}
