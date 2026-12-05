package agents

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The dialog of an interactive agent's program, issue 1931 and rules 18 and 24 of the interactive
// parity design of 2026-12-04. The keeper reports the terminal state WAITING with the dialog's
// text when the program shows a dialog that no hook covers. The server keeps the text, and once
// the terminal has been waiting without a break for the limit of a dialog, the agent waits for
// the owner: its record carries the dialog, its lead lists it as a wait that is answered in the
// worker's terminal, and the owner's reminders count it. The program draws its own permission
// dialog for a moment while a request of the gate is answered, so a shorter wait is no wait.

// terminalDialogWait is how long the terminal must wait without a break before its dialog counts.
const terminalDialogWait = 3 * time.Second

// clearTerminalDialog is the assignment that forgets an agent's dialog: when the state leaves
// WAITING, when the agent stops or fails, when a new start begins and when the writer of a change
// of run mode closes.
const clearTerminalDialog = `terminal_dialog_text = NULL, terminal_waiting_since = NULL, terminal_dialog_shown = false`

// Sentences of the lead's tools about a worker that waits at a dialog.
const (
	// dialogWaitStatement opens the short text of a dialog's wait, so that a text that is cut
	// keeps it.
	dialogWaitStatement = "It is answered in the worker's terminal:"
	// DialogAnswerRefusal is the refusal of answer_worker for a worker that waits at a dialog.
	DialogAnswerRefusal = "The worker waits at a dialog of its program, which only the owner answers in the worker's terminal."
)

// applyTerminalDialog stores the state of a keeper's report with the dialog's text. A report of
// WAITING after WAITING is a redraw of the dialog: it replaces the text and keeps the moment at
// which the wait began, so that the agent stays one wait. Any other state forgets the dialog. The
// silence of a turn counts again from the moment at which a dialog closes, because the stall watch
// left the agent out while it waited (rule 19).
func (s *Service) applyTerminalDialog(ctx context.Context, tx *store.Tx, report *linkv1.AgentTerminalReport, terminalRun *string) error {
	waiting := linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING
	var text *string
	if report.GetState() == waiting {
		text = &report.DialogText
	}
	var wasShown, began bool
	err := tx.QueryRow(ctx, `
WITH old AS (SELECT terminal_state, terminal_dialog_shown FROM agents WHERE id = $1::text FOR UPDATE)
UPDATE agents a SET terminal_state = $2::integer, terminal_run_id = $3::text,
    last_output_at = CASE WHEN old.terminal_state = $4::integer AND $2::integer <> $4::integer AND a.active_turn IS NOT NULL
        THEN clock_timestamp() ELSE a.last_output_at END,
    terminal_dialog_text = $5::text,
    terminal_waiting_since = CASE WHEN $2::integer = $4::integer
        THEN coalesce(CASE WHEN old.terminal_state = $4::integer THEN a.terminal_waiting_since END, clock_timestamp()) END,
    terminal_dialog_shown = $2::integer = $4::integer AND old.terminal_state = $4::integer AND a.terminal_dialog_shown
FROM old WHERE a.id = $1::text
RETURNING old.terminal_dialog_shown, $2::integer = $4::integer AND old.terminal_state <> $4::integer`,
		report.AgentId, report.GetState(), terminalRun, waiting, text).Scan(&wasShown, &began)
	if err != nil {
		return err
	}
	if wasShown {
		// The record shows the dialog: its text changed, or it closed.
		if err := recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", report.AgentId); err != nil {
			return err
		}
	}
	if began {
		s.confirmDialogLater(report.AgentId, s.limits.Dialog)
	}
	return nil
}

// confirmDialogLater confirms the dialog of an agent once the limit of a dialog has passed. The
// sweep confirms a dialog that a restart of the server left unconfirmed.
func (s *Service) confirmDialogLater(agentID string, after time.Duration) {
	ctx := s.watchShutdown
	if ctx == nil {
		ctx = context.Background()
	}
	time.AfterFunc(after, func() {
		if ctx.Err() != nil {
			return
		}
		left, err := s.confirmDialogs(ctx, agentID, nil)
		if err == nil && left > 0 {
			s.confirmDialogLater(agentID, left)
		}
	})
}

// confirmDialogs marks as shown the dialog of each agent, or of the one agent agentID, whose
// terminal has been waiting for the limit of a dialog at now, or at the database's clock when now
// is nil, and saves the agent on the agents watch. For the one agent it returns how long its
// dialog still has to wait, or 0.
func (s *Service) confirmDialogs(ctx context.Context, agentID string, now *time.Time) (time.Duration, error) {
	var left time.Duration
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		left = 0
		rows, err := tx.Query(ctx, `
UPDATE agents SET terminal_dialog_shown = true
WHERE ($1 = '' OR id = $1) AND terminal_state = $2 AND NOT terminal_dialog_shown
    AND terminal_waiting_since <= coalesce($3::timestamptz, clock_timestamp()) - $4::bigint * interval '1 microsecond'
RETURNING id`, agentID, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, now, s.limits.Dialog.Microseconds())
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := recordLeadReference(tx, false, "agents", "", id); err != nil {
				return err
			}
		}
		if agentID == "" || len(ids) > 0 {
			return nil
		}
		// The clocks of the server and the database may differ a little: a dialog that still waits
		// is confirmed when its own limit has passed.
		var micros int64
		err = tx.QueryRow(ctx, `
SELECT ceil(extract(epoch FROM terminal_waiting_since + $3::bigint * interval '1 microsecond' - clock_timestamp()) * 1000000)::bigint
FROM agents WHERE id = $1 AND terminal_state = $2 AND NOT terminal_dialog_shown`,
			agentID, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, s.limits.Dialog.Microseconds()).Scan(&micros)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil && micros > 0 {
			left = time.Duration(micros) * time.Microsecond
		}
		return err
	})
	return left, err
}

// dialogWaits reads the shown dialog of each agent of agentIDs that has one, as a wait that the
// owner answers in the agent's terminal. Its identifier is the agent's own.
func dialogWaits(ctx context.Context, q machines.Querier, agentIDs []string) (map[string]RequestWait, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `
SELECT id, terminal_dialog_text, terminal_waiting_since FROM agents
WHERE id = ANY ($1) AND terminal_dialog_shown AND state NOT IN ('stopped', 'failed') ORDER BY id`, agentIDs)
	if err != nil {
		return nil, err
	}
	type dialog struct {
		ID, Text string
		Since    time.Time
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dialog])
	if err != nil {
		return nil, err
	}
	waits := make(map[string]RequestWait, len(found))
	for _, d := range found {
		waits[d.ID] = RequestWait{
			ID: d.ID, Dialog: true, Question: true, Text: dialogWaitText(d.Text), AskedAt: d.Since, Open: 1,
			Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER,
		}
	}
	return waits, nil
}

// dialogWaitText is the short text of a dialog's wait: the statement that the dialog is answered
// in the worker's terminal, then the dialog's lines joined into one, screened as a request's text
// is and cut to its size.
func dialogWaitText(text string) string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return waitText(dialogWaitStatement + " " + strings.Join(lines, " · "))
}
