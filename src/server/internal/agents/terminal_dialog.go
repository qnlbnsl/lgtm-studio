package agents

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// dialogWaitStatement opens the short text of a dialog's wait. It is the server's own
	// statement and stands outside the quoted text of the program.
	dialogWaitStatement = "It is answered in the worker's terminal."
	// dialogQuoteLeadIn marks the quoted preview as text that the worker's program shows, so that
	// a lead never reads it as the server's or the owner's words (review round 1, finding 2).
	dialogQuoteLeadIn = "The worker's program shows:"
	// dialogPreviewBytes bounds the quoted preview of a dialog, quotes and escapes included.
	dialogPreviewBytes = 180
	// DialogAnswerRefusal is the refusal of answer_worker for a worker that waits at a dialog.
	DialogAnswerRefusal = "The worker waits at a dialog of its program, which only the owner answers in the worker's terminal."
)

// applyTerminalDialog stores the state of a keeper's report with the dialog's text. A report of
// WAITING after WAITING is a redraw of the dialog: it replaces the text and keeps the moment at
// which the wait began, so that the agent stays one wait. Any other state forgets the dialog. The
// silence of a turn counts again from the moment at which a dialog closes, because the stall watch
// left the agent out while it waited (rule 19).
//
// The wait begins at the moment at which the keeper observed the dialog, by the report's own time,
// so that a report that arrived late is not counted from its arrival (review round 1, finding 4).
// A time ahead of the server's clock counts from the server's clock. observed is zero when the
// report carries no time.
func (s *Service) applyTerminalDialog(ctx context.Context, tx *store.Tx, report *linkv1.AgentTerminalReport, terminalRun *string, observed time.Time) error {
	waiting := linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING
	var text *string
	if report.GetState() == waiting {
		normalized := normalizeDialogText(report.DialogText)
		text = &normalized
	}
	var at *time.Time
	if !observed.IsZero() {
		at = &observed
	}
	var wasShown, began bool
	err := tx.QueryRow(ctx, `
WITH old AS (SELECT terminal_state, terminal_dialog_shown FROM agents WHERE id = $1::text FOR UPDATE)
UPDATE agents a SET terminal_state = $2::integer, terminal_run_id = $3::text,
    chat_idle_since = CASE WHEN a.chat_id IS NOT NULL AND a.state = 'idle'
        AND old.terminal_state <> $2::integer THEN clock_timestamp() ELSE a.chat_idle_since END,
    last_output_at = CASE WHEN old.terminal_state = $4::integer AND $2::integer <> $4::integer AND a.active_turn IS NOT NULL
        THEN clock_timestamp() ELSE a.last_output_at END,
    terminal_dialog_text = $5::text,
    terminal_waiting_since = CASE WHEN $2::integer = $4::integer
        THEN coalesce(CASE WHEN old.terminal_state = $4::integer THEN a.terminal_waiting_since END,
            least(coalesce($6::timestamptz, clock_timestamp()), clock_timestamp())) END,
    terminal_dialog_shown = $2::integer = $4::integer AND old.terminal_state = $4::integer AND a.terminal_dialog_shown
FROM old WHERE a.id = $1::text
RETURNING old.terminal_dialog_shown, $2::integer = $4::integer AND old.terminal_state <> $4::integer`,
		report.AgentId, report.GetState(), terminalRun, waiting, text, at).Scan(&wasShown, &began)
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

// dialogConnectionCurrent holds while the agent's machine is connected and its stream has caught
// up: the machine's inventory follows every replayed report, so a dialog that a replay closes is
// closed before it can count (review round 1, findings 3 and 4).
const dialogConnectionCurrent = `EXISTS (
    SELECT FROM link_connections c WHERE c.machine_id = agents.machine_id AND c.agent_starts_received)`

// ForgetUnconnectedDialogs forgets that a dialog is shown when its agent's machine has no current
// connection: a restart of the server removes every connection before the link's end of a stream
// can forget the machine's dialogs, and a stream that replaced another has not caught up yet. The
// server runs it at its start, before it serves, and each sweep runs it again. The next inventory
// of the machine confirms a dialog that still waits (issue 1931, review round 2, finding 2).
func (s *Service) ForgetUnconnectedDialogs(ctx context.Context) error {
	return s.sweepWrites(ctx, func(ctx context.Context, tx *store.Tx) error {
		return showDialogs(ctx, tx, false, "NOT "+dialogConnectionCurrent)
	})
}

// showDialogs changes whether the dialog of each agent that matches the condition is shown. An agent
// that cannot be changed is logged and stays for the next sweep.
func showDialogs(ctx context.Context, tx *store.Tx, shown bool, condition string, args ...any) error {
	ids, err := dialogsToChange(ctx, tx, shown, condition, args...)
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "terminal dialog", ids, func(id string) string { return id }, func(tx *store.Tx, id string) error {
		if changed, err := showDialog(ctx, tx, id, shown, condition, args...); err != nil || !changed {
			return err
		}
		return recordLeadReference(tx, false, "agents", "", id)
	})
}

// dialogsToChange lists the agents that match the condition and whose dialog is not yet as shown says.
func dialogsToChange(ctx context.Context, tx *store.Tx, shown bool, condition string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE "+dialogChange+condition+" ORDER BY id", append([]any{"", shown}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// dialogChange selects the one agent $1, or every agent, whose dialog is not yet as $2 says.
const dialogChange = "($1 = '' OR id = $1) AND terminal_dialog_shown <> $2 AND "

// showDialog changes one agent while it still matches the condition, and reports whether it changed.
// The caller saves the change on the agents watch.
func showDialog(ctx context.Context, tx *store.Tx, id string, shown bool, condition string, args ...any) (bool, error) {
	changed, err := tx.Exec(ctx, "UPDATE agents SET terminal_dialog_shown = $2 WHERE "+dialogChange+condition, append([]any{id, shown}, args...)...)
	return err == nil && changed.RowsAffected() != 0, err
}

// confirmDialogs marks as shown the dialog of each agent, or of the one agent agentID, whose
// terminal has been waiting for the limit of a dialog at now, or at the database's clock when now
// is nil, while its machine's connection is current, and saves the agent on the agents watch. For
// the one agent it returns how long its dialog still has to wait, or 0.
func (s *Service) confirmDialogs(ctx context.Context, agentID string, now *time.Time) (time.Duration, error) {
	const waited = `terminal_state = $3
    AND terminal_waiting_since <= coalesce($4::timestamptz, clock_timestamp()) - $5::bigint * interval '1 microsecond'
    AND ` + dialogConnectionCurrent
	args := []any{linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, now, s.limits.Dialog.Microseconds()}
	if agentID == "" {
		return 0, s.sweepWrites(ctx, func(ctx context.Context, tx *store.Tx) error { return showDialogs(ctx, tx, true, waited, args...) })
	}
	var left time.Duration
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		left = 0
		if changed, err := showDialog(ctx, tx, agentID, true, waited, args...); err != nil {
			return err
		} else if changed {
			return recordLeadReference(tx, false, "agents", "", agentID)
		}
		// The clocks of the server and the database may differ a little: a dialog that still waits
		// is confirmed when its own limit has passed.
		var micros int64
		err := tx.QueryRow(ctx, `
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

// dialogWaitText is the short text of a dialog's wait: the server's statement that the dialog is
// answered in the worker's terminal, then the fixed lead-in and the dialog's lines, joined into
// one, in quotes and cut to a short preview (review round 1, finding 2).
func dialogWaitText(text string) string {
	var lines []string
	for line := range strings.SplitSeq(normalizeDialogText(text), "\n") {
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, line)
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	preview, ending := strings.Join(lines, " · "), ""
	for len(strconv.Quote(preview+ending)) > dialogPreviewBytes {
		_, size := utf8.DecodeLastRuneInString(preview)
		preview, ending = preview[:len(preview)-size], "…"
	}
	return dialogWaitStatement + " " + dialogQuoteLeadIn + " " + strconv.Quote(strings.TrimRight(preview, " ·")+ending) + "."
}

// normalizeDialogText makes the separators of a dialog's lines plain line breaks and removes the
// marks that reorder the text's direction, so that the stored text reads as the terminal drew it
// (review round 1, finding 2).
func normalizeDialogText(text string) string {
	text = strings.ToValidUTF8(text, "\ufffd")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\r', r == '\u0085', r == '\u2028', r == '\u2029':
			return '\n'
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
}

// TerminalStreamClosed forgets that the dialogs of the machine's agents are shown when the
// machine's stream ends: a machine that is not connected shows no wait. The inventory of the next
// stream, after its replay, confirms each dialog that still waits (review round 1, finding 3). No
// other write shares the end of the stream, so it takes every agent and records one refresh for all of
// them. An agent that cannot be changed is logged and stays for the next sweep.
func (s *Service) TerminalStreamClosed(ctx context.Context, tx *store.Tx, machineID string) error {
	const here = "machine_id = $3"
	ids, err := dialogsToChange(ctx, tx, false, here, machineID)
	if err != nil {
		return err
	}
	cleared := false
	for _, id := range ids {
		done, err := sweepAlone(ctx, tx, "terminal dialog", id, func(tx *store.Tx) error {
			_, err := showDialog(ctx, tx, id, false, here, machineID)
			return err
		})
		if err != nil {
			return err
		}
		cleared = cleared || done
	}
	if !cleared {
		return nil
	}
	return recordLeadReference(tx, true, "agents", "", "")
}

// confirmCaughtUpDialogs plans the confirmation of each dialog of the machine that waits, once the
// machine's stream has caught up with its inventory.
func (s *Service) confirmCaughtUpDialogs(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, `
SELECT id FROM agents WHERE machine_id = $1 AND terminal_state = $2 AND NOT terminal_dialog_shown ORDER BY id`,
		machineID, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		// The timer runs after the inventory's write commits.
		s.confirmDialogLater(id, s.limits.Dialog)
	}
	return nil
}
