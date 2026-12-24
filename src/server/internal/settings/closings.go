package settings

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// maxClosingAttempts bounds the requests for one closing report. Studio asks once. Only a session
	// that ended during the request and was resumed is asked again.
	maxClosingAttempts = 3
	// closingWait is how long an agent may take for the turn of its closing report. The session then
	// closes without a report, and Studio shows the reason.
	closingWait = 5 * time.Minute
	// unfiledDays is how long Studio shows a session without its report.
	unfiledDays = 30
	unfiledPage = 50
)

// ClosingRequest is the message that asks an agent for its closing report.
const ClosingRequest = "This session is about to close, and session recording is on. Call submit_session_report once now. " +
	"Give one concrete lesson from this session with outcome and improvement, or give only no_lesson with the reason that there is none. " +
	"Omit secrets, paths, raw output and conversation excerpts. Do no other work in this turn. " +
	"If the tool is missing or refuses the report twice, say so in one sentence and end the turn."

// ClosingStep is what a session that is about to close still needs.
type ClosingStep int

const (
	// ClosingSettled lets the session close.
	ClosingSettled ClosingStep = iota
	// ClosingWaits keeps the session open for the turn of the request, until its deadline.
	ClosingWaits
	// ClosingDue asks the agent for its report.
	ClosingDue
)

// Closings enforces the closing reports of sessions. The row of a stretch of work is the one key
// that a request, a report and a recovery share, so a repeated call never makes a second obligation.
// With recording off, it asks for nothing and keeps nothing. Every method that decides about a
// report locks the recording preference first, so that a change of it never overtakes the decision.
type Closings struct{}

type closing struct {
	project, repository, state, reason string
	from, last                         int64
	active                             *int64
	askTurn                            int64
	attempts                           int
	deadline                           *time.Time
	open, worked                       bool
}

func (c closing) owed() bool { return c.open || c.worked }

// lockRecording holds the recording preference for the rest of the write and reports it.
func lockRecording(ctx context.Context, tx *store.Tx) (enabled bool, err error) {
	err = tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id=1 FOR UPDATE").Scan(&enabled)
	return enabled, err
}

// readClosing reads the open stretch of an agent, or the stretch that began after the last settled
// one. found is false when recording is off, or when the role files no closing report. Reading,
// searching and answering a question are no work to report. The chats count only changes and
// commands, because their calls of Studio's own tools are mostly lookups. A turn that began before
// recording was switched on is no work to report either, whenever its output arrives.
func readClosing(ctx context.Context, q machines.Querier, agentID string) (closing, bool, error) {
	var c closing
	err := q.QueryRow(ctx, `
SELECT coalesce(a.project_id,''), coalesce(p.repository_id,c.repository_id,''), a.last_turn, a.active_turn,
    coalesce(o.state,''), coalesce(o.reason,''), coalesce(o.ask_turn,0), coalesce(o.attempts,0), o.deadline, o.agent_id IS NOT NULL,
    coalesce(o.from_turn, (SELECT max(d.through_turn) FROM session_closings d WHERE d.agent_id=a.id), 0)
FROM session_report_settings s JOIN agents a ON a.id=$1
LEFT JOIN projects p ON p.id=a.project_id LEFT JOIN chats c ON c.agent_id=a.id
LEFT JOIN session_closings o ON o.agent_id=a.id AND o.state IN ('asked','interrupted')
WHERE s.id=1 AND s.enabled AND NOT a.chat_retired
AND a.role IN ('lead','team_lead','builder','test_writer','reviewer','repository_chat','project_chat')`, agentID).
		Scan(&c.project, &c.repository, &c.last, &c.active, &c.state, &c.reason, &c.askTurn, &c.attempts, &c.deadline, &c.open, &c.from)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	if err != nil || c.open {
		return c, err == nil, err
	}
	err = q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM thread_items i JOIN agents a ON a.id=i.agent_id
JOIN thread_items u ON u.agent_id=i.agent_id AND u.number=i.turn
WHERE i.agent_id=$1 AND i.turn>$2 AND i.kind='tools'
AND coalesce(u.turn_opened_at,u.began_at)>=(SELECT enabled_at FROM session_report_settings WHERE id=1)
AND (i.tool_kind IN ($3,$4,$5,$6) OR i.tool_kind=$7 AND a.role NOT IN ('repository_chat','project_chat')))`, agentID, c.from,
		int32(linkv1.ToolKind_TOOL_KIND_EDIT), int32(linkv1.ToolKind_TOOL_KIND_DELETE), int32(linkv1.ToolKind_TOOL_KIND_MOVE),
		int32(linkv1.ToolKind_TOOL_KIND_EXECUTE), int32(linkv1.ToolKind_TOOL_KIND_OTHER)).Scan(&c.worked)
	return c, true, err
}

// lockClosing is readClosing under the lock of the recording preference. It takes the lock only for
// an agent that owes a report, because most sessions end without one.
func lockClosing(ctx context.Context, tx *store.Tx, agentID string) (closing, bool, error) {
	c, found, err := readClosing(ctx, tx, agentID)
	if err != nil || !found || !c.owed() {
		return c, found, err
	}
	if _, err := lockRecording(ctx, tx); err != nil {
		return c, false, err
	}
	return readClosing(ctx, tx, agentID)
}

// Owes reports whether a request of the agent's closing report is due now. It changes nothing.
func (*Closings) Owes(ctx context.Context, q machines.Querier, agentID string) (bool, error) {
	c, found, err := readClosing(ctx, q, agentID)
	return err == nil && found && c.owed() && c.state != "asked", err
}

// Next decides whether the session of an idle agent may close. Studio asks once. A request whose
// turn is gone never reached the agent, because the end of its turn settles every request that did.
func (*Closings) Next(ctx context.Context, tx *store.Tx, agentID string) (ClosingStep, error) {
	c, found, err := lockClosing(ctx, tx, agentID)
	switch {
	case err != nil || !found || !c.owed():
		return ClosingSettled, err
	case c.state == "asked" && c.active != nil:
		return ClosingWaits, nil
	case c.state == "asked":
		return ClosingSettled, closeWithout(ctx, tx, agentID, "unavailable", "not_delivered")
	case c.attempts >= maxClosingAttempts:
		return ClosingSettled, closeWithout(ctx, tx, agentID, "unavailable", c.reason)
	}
	return ClosingDue, nil
}

// Asked records the request that opened the turn, and the deadline of its answer. closes is true when
// the agent stops after it.
func (*Closings) Asked(ctx context.Context, tx *store.Tx, agentID string, turn int64, closes bool) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO session_closings (agent_id,from_turn,through_turn,project_id,repository_id,state,ask_turn,attempts,deadline,closes)
VALUES ($1,$2,$3,$4,$5,'asked',$3,1,$6,$7)
ON CONFLICT (agent_id,from_turn) DO UPDATE SET state='asked', reason='', through_turn=$3, ask_turn=$3, deadline=$6, closes=$7,
attempts=session_closings.attempts+1, updated_at=CURRENT_TIMESTAMP`, agentID, c.from, turn, c.project, c.repository, time.Now().Add(closingWait), closes)
	return err
}

// NotAsked closes the stretch of an agent that cannot be asked, for the reason.
func (*Closings) NotAsked(ctx context.Context, tx *store.Tx, agentID, reason string) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found || !c.owed() {
		return err
	}
	if !c.open {
		if err := openClosing(ctx, tx, agentID, c); err != nil {
			return err
		}
	}
	return closeWithout(ctx, tx, agentID, "unavailable", reason)
}

// Request is what Studio knows of a turn that asked for a closing report.
type Request struct {
	// Asked is false for every other turn.
	Asked bool
	// Stands is false once the request was answered, was given up, or recording was switched off.
	Stands bool
	// Closes is true when the agent stops after the request.
	Closes bool
}

// RequestTurn reads the request that a turn of the agent asked.
func (*Closings) RequestTurn(ctx context.Context, q machines.Querier, agentID string, turn int64) (Request, error) {
	var state string
	r := Request{Asked: true}
	err := q.QueryRow(ctx, "SELECT state, closes FROM session_closings WHERE agent_id=$1 AND ask_turn=$2", agentID, turn).Scan(&state, &r.Closes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, nil
	}
	r.Stands = state == "asked"
	return r, err
}

// TurnEnded settles the request of a turn that ended. The agent is not asked again, because its
// session is about to close. joined is true when another message joined the turn. The session then
// went on with its work, and Studio asks when it closes the next time.
func (*Closings) TurnEnded(ctx context.Context, tx *store.Tx, agentID string, turn int64, outcome linkv1.TurnOutcome, joined bool) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found || c.state != "asked" || c.askTurn != turn {
		return err
	}
	if joined {
		_, err := tx.Exec(ctx, "DELETE FROM session_closings WHERE agent_id=$1 AND state='asked'", agentID)
		return err
	}
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
		if c.reason == "refused" {
			return closeWithout(ctx, tx, agentID, "unavailable", "refused")
		}
		return closeWithout(ctx, tx, agentID, "missing", "not_filed")
	case linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED:
		return closeWithout(ctx, tx, agentID, "missing", "cancelled")
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		return closeWithout(ctx, tx, agentID, "unavailable", "usage_limit")
	}
	return closeWithout(ctx, tx, agentID, "unavailable", "turn_failed")
}

// Refused keeps the refusal of a report as the reason of the open request.
func (*Closings) Refused(ctx context.Context, tx *store.Tx, agentID string) error {
	_, err := tx.Exec(ctx, "UPDATE session_closings SET reason='refused' WHERE agent_id=$1 AND state='asked'", agentID)
	return err
}

// Ended marks the stretch of an agent that stopped or failed before its report. The next start of
// the agent keeps the row, and Studio asks again when that start closes. resumes is true when Studio
// resumes the agent by itself, so that only a request that was under way counts as interrupted.
func (*Closings) Ended(ctx context.Context, tx *store.Tx, agentID, state string, resumes bool) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found || !c.owed() || resumes && c.state != "asked" {
		return err
	}
	if !c.open {
		if err := openClosing(ctx, tx, agentID, c); err != nil {
			return err
		}
	}
	return closeWithout(ctx, tx, agentID, "interrupted", state)
}

// ClosingAgent is an agent whose request needs Studio's hand.
type ClosingAgent struct{ MachineID, AgentID string }

// Overdue lists the agents whose request was cancelled, was not answered in time, or lost its turn.
func (*Closings) Overdue(ctx context.Context, q machines.Querier, now time.Time) ([]ClosingAgent, error) {
	rows, err := q.Query(ctx, `
SELECT a.machine_id, a.id FROM session_closings o JOIN agents a ON a.id=o.agent_id
WHERE o.state='asked' AND (o.deadline<=$1 OR a.active_turn IS DISTINCT FROM o.ask_turn)
   OR o.state='cancelled' AND o.deadline IS NOT NULL
ORDER BY a.id`, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ClosingAgent])
}

// Expire settles one overdue request under the lock of its machine and returns its turn, or zero when
// none is overdue. active is true while the turn still runs. joined tells whether another message
// joined the turn. Such a turn does other work, so its request waits for its end.
func (*Closings) Expire(ctx context.Context, tx *store.Tx, agentID string, now time.Time, joined func(turn int64) (bool, error)) (turn int64, active bool, err error) {
	if _, err := lockRecording(ctx, tx); err != nil {
		return 0, false, err
	}
	var state string
	var current *int64
	err = tx.QueryRow(ctx, `
SELECT o.state, o.ask_turn, a.active_turn FROM session_closings o JOIN agents a ON a.id=o.agent_id
WHERE o.agent_id=$1 AND (o.state='asked' AND (o.deadline<=$2 OR a.active_turn IS DISTINCT FROM o.ask_turn)
   OR o.state='cancelled' AND o.deadline IS NOT NULL) ORDER BY o.from_turn DESC LIMIT 1`, agentID, now).Scan(&state, &turn, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	active = current != nil && *current == turn
	if active {
		other, err := joined(turn)
		if err != nil {
			return 0, false, err
		}
		if other {
			_, err = tx.Exec(ctx, "UPDATE session_closings SET deadline=NULL WHERE agent_id=$1 AND ask_turn=$2", agentID, turn)
			return 0, false, err
		}
	}
	if state == "cancelled" {
		_, err = tx.Exec(ctx, "UPDATE session_closings SET deadline=NULL WHERE agent_id=$1 AND state='cancelled'", agentID)
		return turn, active, err
	}
	reason := "not_delivered"
	if active {
		reason = "no_answer"
	}
	return turn, active, closeWithout(ctx, tx, agentID, "unavailable", reason)
}

// cancelClosings ends every request when recording is switched off. Nothing is owed any more, and no
// list of missing reports stays. The turn of a request stays known, so that its answer is refused
// and never becomes the agent's last answer.
func cancelClosings(ctx context.Context, tx *store.Tx) error {
	if _, err := tx.Exec(ctx, "DELETE FROM session_closings WHERE ask_turn=0 AND state NOT IN ('reported','no_lesson')"); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE session_closings SET state='cancelled', reason='', updated_at=CURRENT_TIMESTAMP,
deadline=CASE WHEN state='asked' THEN CURRENT_TIMESTAMP END WHERE state NOT IN ('reported','no_lesson','cancelled')`)
	return err
}

// AwaitPlace records that a lead waits until the agent's session has closed.
func (*Closings) AwaitPlace(ctx context.Context, tx *store.Tx, agentID, leadID string) error {
	_, err := tx.Exec(ctx, "INSERT INTO session_closing_waits (agent_id,lead_id) VALUES ($1,$2) ON CONFLICT DO NOTHING", agentID, leadID)
	return err
}

// AwaitPlaces records that a lead waits for the place of any agent of the machine that
// stops after its closing report. It reports whether there is one.
func (*Closings) AwaitPlaces(ctx context.Context, tx *store.Tx, machineID, leadID string) (bool, error) {
	tag, err := tx.Exec(ctx, `
INSERT INTO session_closing_waits (agent_id,lead_id)
SELECT a.id, $2 FROM session_closings o JOIN agents a ON a.id=o.agent_id
WHERE a.machine_id=$1 AND a.id<>$2 AND a.role<>'lead' AND o.state='asked' AND o.closes
ON CONFLICT (agent_id,lead_id) DO UPDATE SET lead_id=excluded.lead_id`, machineID, leadID)
	return tag.RowsAffected() > 0, err
}

// Waiting takes the leads that wait for the place of an agent that ended.
func (*Closings) Waiting(ctx context.Context, tx *store.Tx, agentID string) ([]string, error) {
	rows, err := tx.Query(ctx, "SELECT lead_id FROM session_closing_waits WHERE agent_id=$1 ORDER BY lead_id", agentID)
	if err != nil {
		return nil, err
	}
	leads, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(leads) == 0 {
		return nil, err
	}
	_, err = tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE agent_id=$1", agentID)
	return leads, err
}

func openClosing(ctx context.Context, tx *store.Tx, agentID string, c closing) error {
	_, err := tx.Exec(ctx, `
INSERT INTO session_closings (agent_id,from_turn,through_turn,project_id,repository_id,state) VALUES ($1,$2,$3,$4,$5,'interrupted')`,
		agentID, c.from, c.last, c.project, c.repository)
	return err
}

func closeWithout(ctx context.Context, tx *store.Tx, agentID, state, reason string) error {
	_, err := tx.Exec(ctx, `UPDATE session_closings SET state=$2, reason=$3, deadline=NULL, updated_at=CURRENT_TIMESTAMP
WHERE agent_id=$1 AND state IN ('asked','interrupted')`, agentID, state, reason)
	return err
}

// settleClosing settles one stretch of work through its current turn with its saved report. An
// earlier stretch that closed without a report keeps its reason.
func settleClosing(ctx context.Context, tx *store.Tx, agentID, state string, c closing) error {
	turn := c.last
	if c.active != nil {
		turn = *c.active
	}
	if !c.open {
		if err := openClosing(ctx, tx, agentID, c); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE session_closings SET state=$2, reason='', deadline=NULL, through_turn=$3, updated_at=CURRENT_TIMESTAMP
WHERE agent_id=$1 AND state IN ('asked','interrupted')`, agentID, state, turn)
	return err
}

// settledReport reports whether the newest settled stretch of the agent has a report, and where that
// stretch began.
func settledReport(ctx context.Context, tx *store.Tx, agentID string) (from int64, reported bool, err error) {
	err = tx.QueryRow(ctx, `SELECT from_turn, state IN ('reported','no_lesson') FROM session_closings
WHERE agent_id=$1 ORDER BY from_turn DESC LIMIT 1`, agentID).Scan(&from, &reported)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return from, reported, err
}

var unfiledReasons = map[string]v1.UnfiledReason{
	"not_filed":     v1.UnfiledReason_UNFILED_REASON_NOT_FILED,
	"refused":       v1.UnfiledReason_UNFILED_REASON_REFUSED,
	"turn_failed":   v1.UnfiledReason_UNFILED_REASON_TURN_FAILED,
	"cancelled":     v1.UnfiledReason_UNFILED_REASON_CANCELLED,
	"usage_limit":   v1.UnfiledReason_UNFILED_REASON_USAGE_LIMIT,
	"not_delivered": v1.UnfiledReason_UNFILED_REASON_NOT_DELIVERED,
	"stopped":       v1.UnfiledReason_UNFILED_REASON_STOPPED,
	"failed":        v1.UnfiledReason_UNFILED_REASON_FAILED,
	"no_answer":     v1.UnfiledReason_UNFILED_REASON_NO_ANSWER,
}

// readUnfiled lists the sessions without their report. A request that is under way is not one yet.
func readUnfiled(ctx context.Context, tx *store.ReadTx, repositoryID string, result *v1.ListSessionReportsResponse) error {
	rows, err := tx.Query(ctx, `
SELECT agent_id, project_id, repository_id, reason, updated_at FROM session_closings
WHERE state NOT IN ('asked','reported','no_lesson','cancelled') AND updated_at>=$1 AND ($2='' OR repository_id=$2)
ORDER BY updated_at DESC, agent_id, from_turn DESC LIMIT $3`, time.Now().AddDate(0, 0, -unfiledDays), repositoryID, unfiledPage)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		r := &v1.UnfiledSessionReport{}
		var reason string
		var at time.Time
		if err := rows.Scan(&r.AgentId, &r.ProjectId, &r.RepositoryId, &reason, &at); err != nil {
			return err
		}
		r.Reason, r.RecordedAt = unfiledReasons[reason], timestamppb.New(at)
		result.Unfiled = append(result.Unfiled, r)
	}
	return rows.Err()
}
