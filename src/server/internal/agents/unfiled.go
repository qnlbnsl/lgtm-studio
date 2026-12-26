package agents

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The startup and periodic sweeps use the same evidence. A finished turn sets
// last_answer_turn even if it produced no text. A cancelled turn leaves a note.
// A worker can claim a task during its turn, but a fresh assignment must not
// be mistaken for an unanswered task from an earlier turn.
// An open post (status 2) belongs to its author even without a task reference.
const unfiledWork = `
 FROM tasks t JOIN agents a ON a.id = t.holder_agent_id
 JOIN task_events e ON e.task_id = t.id AND e.number = (
    SELECT max(ev.number) FROM task_events ev WHERE ev.task_id = t.id AND ev.kind IN (3, 4))
 LEFT JOIN task_filing_reminders r ON r.task_id = t.id AND r.event_number = e.number
 WHERE t.state = 'claimed' AND a.state = 'idle' AND a.started_by_agent_id IS NOT NULL
 AND a.start_id IS NOT NULL AND a.active_turn IS NULL AND a.chat_id IS NULL AND a.handoff_mode IS NULL
 AND (r.task_id IS NULL OR (NOT r.notified AND a.last_turn >= r.reminder_turn))
 AND (e.kind = 3 OR a.last_output_at >= e.at OR EXISTS (
    SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
    AND coalesce(i.turn_opened_at, i.began_at) >= e.at))
 AND (a.last_answer_turn = a.last_turn OR (a.cancel_requested_turn IS DISTINCT FROM a.last_turn AND EXISTS (
    SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn AND i.kind = 'note' AND i.note_kind = 1)))
 AND NOT EXISTS (SELECT 1 FROM posts p WHERE p.author_agent_id = a.id AND p.status = 2 AND NOT p.purged)
 AND NOT EXISTS (SELECT 1 FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id)
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_messages m WHERE m.agent_id = a.id AND NOT m.dispatched)
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id = a.id)`

type unfiledTask struct {
	Worker, Lead, Name, Harness, SignIn, Task, Title string
	Event                                            int32
	Turn                                             int64
	Finished, RefusedLocally, Reminded               bool
}

// The machine lock serializes the decision with turn ends and delivery. Each
// reminder or notice commits together with its assignment record.
func (s *Service) watchUnfiled(ctx context.Context, tx *store.Tx, machine string) error {
	if s.WorkerBoard == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT a.id, a.started_by_agent_id, a.name, a.harness, coalesce(a.sign_in_id,''), t.id, t.title,
 e.number, a.last_turn, coalesce(a.last_answer_turn = a.last_turn, false),
    EXISTS (SELECT 1 FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
        AND i.kind = 'note' AND i.note_kind = $2), r.task_id IS NOT NULL`+unfiledWork+` AND a.machine_id = $1 ORDER BY t.id`, machine, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED))
	if err != nil {
		return err
	}
	tasks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[unfiledTask])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "unfiled task", tasks, func(t unfiledTask) string { return t.Task }, func(tx *store.Tx, t unfiledTask) error {
		if !t.Finished && !t.RefusedLocally {
			if s.requests.AutomaticRefusal == nil {
				return nil
			}
			auto, err := s.requests.AutomaticRefusal(ctx, tx, t.Worker, t.Turn)
			if err != nil || !auto {
				return err
			}
		}
		ids := []string{t.Worker}
		waits, err := s.waitsOf(ctx, tx, ids, ids)
		if err != nil || len(waits[t.Worker]) > 0 {
			return err
		}
		standing, err := s.startStanding(ctx, tx, machine, t.Harness, t.SignIn)
		if err != nil || standing.Refused != "" {
			return err
		}
		if t.Reminded {
			if out, err := s.accountOutOfUsage(ctx, tx, t.Worker); err != nil || out {
				return err
			}
			key := fmt.Sprintf("unfiled/%s/%d", t.Task, t.Event)
			text := fmt.Sprintf("%s (%s) still holds task %s (%s) after a reminder. Use read_worker to read the last answer, if any, and help or replace the worker.", t.Name, t.Worker, t.Title, t.Task)
			if err := s.WorkerBoard.WorkerEvent(ctx, tx, t.Worker, t.Lead, t.Task, key, text, linkv1.PostKind_POST_KIND_BLOCKED); err != nil {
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
		_, err = tx.Exec(ctx, "INSERT INTO task_filing_reminders(task_id,event_number,reminder_turn) VALUES($1,$2,$3)", t.Task, t.Event, int64(sent.Turn))
		return err
	})
}
