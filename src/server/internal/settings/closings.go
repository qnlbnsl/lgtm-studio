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

// Closings enforces the closing reports of sessions. One request is one row with its own identifier,
// which travels with the agent's turn and comes back with the report. Studio accepts a report only
// for a request that is open, so an answer never settles other work. With recording off, it asks for
// nothing and keeps nothing. Every method that decides about a report locks the recording preference
// first, so that a change of it never overtakes the decision.
type Closings struct{}

type closing struct {
	project, repository string
	active              *int64
	// id, state, reason and attempts belong to the open row, or are empty.
	id, state, reason string
	attempts          int
	// worked is true when work was verified that no request has taken over.
	worked bool
}

func (c closing) owed() bool { return c.id != "" || c.worked }

// lockRecording holds the recording preference for the rest of the write and reports it.
func lockRecording(ctx context.Context, tx *store.Tx) (enabled bool, err error) {
	err = tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id=1 FOR UPDATE").Scan(&enabled)
	return enabled, err
}

// readClosing reads the open request of an agent and its verified work. found is false when
// recording is off, or when the role files no closing report. A turn that began before recording was
// switched on is no work to report.
func readClosing(ctx context.Context, q machines.Querier, agentID string) (c closing, found bool, err error) {
	err = q.QueryRow(ctx, `
SELECT coalesce(a.project_id,''), coalesce(p.repository_id,c.repository_id,''), a.active_turn,
    coalesce(o.id,''), coalesce(o.state,''), coalesce(o.reason,''), coalesce(o.attempts,0),
    EXISTS (SELECT 1 FROM session_work w JOIN thread_items u ON u.agent_id=w.agent_id AND u.number=w.turn
        WHERE w.agent_id=a.id AND coalesce(u.turn_opened_at,u.began_at)>=s.enabled_at)
FROM session_report_settings s JOIN agents a ON a.id=$1
LEFT JOIN projects p ON p.id=a.project_id LEFT JOIN chats c ON c.agent_id=a.id
LEFT JOIN session_closings o ON o.agent_id=a.id AND o.state IN ('asked','interrupted')
WHERE s.id=1 AND s.enabled AND NOT a.chat_retired
AND a.role IN ('lead','team_lead','builder','test_writer','reviewer','repository_chat','project_chat')`, agentID).
		Scan(&c.project, &c.repository, &c.active, &c.id, &c.state, &c.reason, &c.attempts, &c.worked)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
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

// Worked records verified work of the agent in the turn: a finished assignment, a changed file, a
// commit or a change of the board. The turn of a request is no work, except after a message of
// somebody joined it. With recording off it keeps nothing. A turn of zero is the running turn, or
// the last one of an idle agent.
func (*Closings) Worked(ctx context.Context, tx *store.Tx, agentID string, turn int64) error {
	var fresh bool
	if err := tx.QueryRow(ctx, `
SELECT CASE WHEN $2::bigint=0 THEN coalesce(a.active_turn,a.last_turn) ELSE $2 END, s.enabled
    AND NOT EXISTS (SELECT 1 FROM session_work w WHERE w.agent_id=a.id AND w.turn>=CASE WHEN $2::bigint=0 THEN coalesce(a.active_turn,a.last_turn) ELSE $2 END)
FROM agents a JOIN session_report_settings s ON s.id=1 WHERE a.id=$1`, agentID, turn).Scan(&turn, &fresh); err != nil || !fresh {
		return err
	}
	if enabled, err := lockRecording(ctx, tx); err != nil || !enabled {
		return err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO session_work (agent_id,turn)
SELECT a.id, $2 FROM agents a
WHERE a.id=$1 AND (NOT EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id=a.id AND o.ask_turn=$2)
    OR EXISTS (SELECT 1 FROM thread_items i WHERE i.agent_id=a.id AND i.turn=$2 AND i.kind='user' AND i.number<>$2))
ON CONFLICT (agent_id) DO UPDATE SET turn=excluded.turn`, agentID, turn)
	return err
}

// Owes reports whether a request of the agent's closing report is due now. It changes nothing.
func (*Closings) Owes(ctx context.Context, q machines.Querier, agentID string) (bool, error) {
	c, found, err := readClosing(ctx, q, agentID)
	return err == nil && found && c.owed() && c.state != "asked", err
}

// Next decides whether the session of an idle agent may close. Studio asks once. A request whose
// turn is gone never reached the agent, because the end of its turn settles every request that did.
// With ClosingDue it returns the identifier of the request to ask.
func (*Closings) Next(ctx context.Context, tx *store.Tx, agentID string) (ClosingStep, string, error) {
	c, found, err := lockClosing(ctx, tx, agentID)
	switch {
	case err != nil || !found || !c.owed():
		return ClosingSettled, "", err
	case c.state == "asked" && c.active != nil:
		return ClosingWaits, "", nil
	case c.state == "asked":
		return ClosingSettled, "", settle(ctx, tx, c.id, "unavailable", "not_delivered")
	case c.attempts >= maxClosingAttempts:
		return ClosingSettled, "", settle(ctx, tx, c.id, "unavailable", c.reason)
	}
	// Also an interrupted request gets a new identifier, because work may have followed it.
	id, err := store.NewID()
	return ClosingDue, id, err
}

// Asked records that the turn asks the request, and the deadline of the turn. closes is true when
// the agent stops after it. The request takes the agent's work over.
func (*Closings) Asked(ctx context.Context, tx *store.Tx, agentID, id string, turn int64, closes bool) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	row, err := open(ctx, tx, agentID, id, c)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE session_closings SET id=$2, state='asked', reason='', ask_turn=$3, deadline=$4, closes=$5,
attempts=attempts+1, updated_at=CURRENT_TIMESTAMP WHERE id=$1`, row, id, turn, time.Now().Add(closingWait), closes)
	return err
}

// NotAsked closes the session of an agent that cannot be asked, for the reason.
func (*Closings) NotAsked(ctx context.Context, tx *store.Tx, agentID, reason string) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found || !c.owed() {
		return err
	}
	id, err := open(ctx, tx, agentID, "", c)
	if err != nil {
		return err
	}
	return settle(ctx, tx, id, "unavailable", reason)
}

// Request is what Studio knows of a turn that asked for a closing report.
type Request struct {
	// ID is empty for every other turn.
	ID string
	// Stands is false once the request was answered, was given up, or recording was switched off.
	Stands bool
	// Closes is true when the agent stops after the request.
	Closes bool
}

// Asked reports whether the turn asked for a closing report.
func (r Request) Asked() bool { return r.ID != "" }

// RequestTurn reads the request that a turn of the agent asked.
func (*Closings) RequestTurn(ctx context.Context, q machines.Querier, agentID string, turn int64) (r Request, err error) {
	err = q.QueryRow(ctx, "SELECT id, state='asked', closes FROM session_closings WHERE agent_id=$1 AND ask_turn=$2", agentID, turn).
		Scan(&r.ID, &r.Stands, &r.Closes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, nil
	}
	return r, err
}

// TurnEnded settles a request whose turn ended. The agent is not asked again, because its session is
// about to close. joined is true when another message joined the turn. The session then went on with
// its work, and Studio asks when it closes the next time.
func (c *Closings) TurnEnded(ctx context.Context, tx *store.Tx, agentID string, turn int64, id string, outcome linkv1.TurnOutcome, joined bool) error {
	if _, err := lockRecording(ctx, tx); err != nil {
		return err
	}
	var asked bool
	var reason string
	if err := tx.QueryRow(ctx, "UPDATE session_closings SET deadline=NULL WHERE id=$1 RETURNING state='asked', reason", id).Scan(&asked, &reason); err != nil || !asked {
		return err
	}
	if joined {
		if _, err := tx.Exec(ctx, "DELETE FROM session_closings WHERE id=$1", id); err != nil {
			return err
		}
		return c.Worked(ctx, tx, agentID, turn)
	}
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
		if reason == "refused" {
			return settle(ctx, tx, id, "unavailable", "refused")
		}
		return settle(ctx, tx, id, "missing", "not_filed")
	case linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED:
		return settle(ctx, tx, id, "missing", "cancelled")
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		return settle(ctx, tx, id, "unavailable", "usage_limit")
	}
	return settle(ctx, tx, id, "unavailable", "turn_failed")
}

// Refused keeps the refusal of a report as the reason of its open request.
func (*Closings) Refused(ctx context.Context, tx *store.Tx, id string) error {
	_, err := tx.Exec(ctx, "UPDATE session_closings SET reason='refused' WHERE id=$1 AND state='asked'", id)
	return err
}

// Ended marks the session of an agent that stopped or failed before its report. The next start of
// the agent keeps the row, and Studio asks again when that start closes. resumes is true when Studio
// resumes the agent by itself, so that only a request that was under way counts as interrupted.
func (*Closings) Ended(ctx context.Context, tx *store.Tx, agentID, state string, resumes bool) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE session_closings SET deadline=NULL WHERE agent_id=$1 AND deadline IS NOT NULL", agentID); err != nil {
		return err
	}
	if !found || !c.owed() || resumes && c.state != "asked" {
		return nil
	}
	id, err := open(ctx, tx, agentID, "", c)
	if err != nil {
		return err
	}
	return settle(ctx, tx, id, "interrupted", state)
}

// ClosingAgent is an agent whose request needs Studio's hand.
type ClosingAgent struct{ MachineID, AgentID string }

// overdue holds for a request o of an agent a whose turn passed its deadline, or lost its turn.
const overdue = `(o.deadline<=$1 OR (o.deadline IS NOT NULL OR o.state='asked') AND a.active_turn IS DISTINCT FROM o.ask_turn)`

// Overdue lists the agents whose request was cancelled, did not end in time, or lost its turn.
func (*Closings) Overdue(ctx context.Context, q machines.Querier, now time.Time) ([]ClosingAgent, error) {
	rows, err := q.Query(ctx, "SELECT DISTINCT a.machine_id, a.id FROM session_closings o JOIN agents a ON a.id=o.agent_id WHERE "+overdue+" ORDER BY a.id", now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ClosingAgent])
}

// Expire ends the wait for one overdue turn under the lock of its machine. A saved report stays. It
// returns the turn, or zero when none is overdue. active is true while the turn still runs. joined
// tells whether another message joined the turn. Such a turn does other work and has no deadline.
func (*Closings) Expire(ctx context.Context, tx *store.Tx, agentID string, now time.Time, joined func(turn int64) (bool, error)) (turn int64, active bool, err error) {
	if _, err := lockRecording(ctx, tx); err != nil {
		return 0, false, err
	}
	var id, state string
	var current *int64
	err = tx.QueryRow(ctx, "SELECT o.id, o.state, o.ask_turn, a.active_turn FROM session_closings o JOIN agents a ON a.id=o.agent_id WHERE "+
		overdue+" AND o.agent_id=$2 ORDER BY o.ask_turn DESC LIMIT 1", now, agentID).Scan(&id, &state, &turn, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if _, err := tx.Exec(ctx, "UPDATE session_closings SET deadline=NULL WHERE id=$1", id); err != nil {
		return 0, false, err
	}
	active = current != nil && *current == turn
	if active {
		if other, err := joined(turn); err != nil || other {
			return 0, false, err
		}
	}
	if state != "asked" {
		return turn, active, nil
	}
	reason := "not_delivered"
	if active {
		reason = "no_answer"
	}
	return turn, active, settle(ctx, tx, id, "unavailable", reason)
}

// cancelClosings ends every request when recording is switched off. Nothing is owed any more, and no
// list of missing reports stays. A request stays known, so that its answer is refused and never
// becomes the agent's last answer.
func cancelClosings(ctx context.Context, tx *store.Tx) error {
	for _, query := range []string{
		"DELETE FROM session_work",
		"DELETE FROM session_closings WHERE ask_turn=0 AND state NOT IN ('reported','no_lesson')",
		`UPDATE session_closings SET state='cancelled', reason='', updated_at=CURRENT_TIMESTAMP,
deadline=CASE WHEN state='asked' THEN CURRENT_TIMESTAMP END WHERE state NOT IN ('reported','no_lesson','cancelled')`,
	} {
		if _, err := tx.Exec(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

// AwaitPlace records that a lead waits until the agent has ended.
func (*Closings) AwaitPlace(ctx context.Context, tx *store.Tx, machineID, agentID, leadID string) error {
	_, err := tx.Exec(ctx, "INSERT INTO session_closing_waits (machine_id,agent_id,lead_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", machineID, agentID, leadID)
	return err
}

// AwaitAnyPlace records that a lead was refused a place on the machine and waits for the next one.
func (c *Closings) AwaitAnyPlace(ctx context.Context, tx *store.Tx, machineID, leadID string) error {
	return c.AwaitPlace(ctx, tx, machineID, "", leadID)
}

// GotPlace ends the wait of a lead for any place on the machine where its worker got one.
func (*Closings) GotPlace(ctx context.Context, tx *store.Tx, leadID, workerID string) error {
	_, err := tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE lead_id=$1 AND agent_id='' AND machine_id=(SELECT machine_id FROM agents WHERE id=$2)", leadID, workerID)
	return err
}

// Waiting takes the leads that wait for the place of an agent that ended, each once.
func (*Closings) Waiting(ctx context.Context, tx *store.Tx, machineID, agentID string) ([]string, error) {
	rows, err := tx.Query(ctx, "SELECT DISTINCT lead_id FROM session_closing_waits WHERE machine_id=$1 AND agent_id IN ('',$2) AND lead_id<>$2 ORDER BY lead_id", machineID, agentID)
	if err != nil {
		return nil, err
	}
	leads, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE machine_id=$1 AND agent_id IN ('',$2) OR lead_id=$2", machineID, agentID)
	return leads, err
}

// open returns the agent's open row. Without one it makes the row id, or a new one, which takes the
// agent's work over.
func open(ctx context.Context, tx *store.Tx, agentID, id string, c closing) (string, error) {
	if _, err := tx.Exec(ctx, "DELETE FROM session_work WHERE agent_id=$1", agentID); err != nil || c.id != "" {
		return c.id, err
	}
	if id == "" {
		var err error
		if id, err = store.NewID(); err != nil {
			return "", err
		}
	}
	_, err := tx.Exec(ctx, "INSERT INTO session_closings (id,agent_id,project_id,repository_id,state) VALUES ($1,$2,$3,$4,'interrupted')",
		id, agentID, c.project, c.repository)
	return id, err
}

// settle gives a row its state and reason. The deadline of its turn stays.
func settle(ctx context.Context, tx *store.Tx, id, state, reason string) error {
	_, err := tx.Exec(ctx, "UPDATE session_closings SET state=$2, reason=$3, updated_at=CURRENT_TIMESTAMP WHERE id=$1", id, state, reason)
	return err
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
ORDER BY updated_at DESC, agent_id, id LIMIT $3`, time.Now().AddDate(0, 0, -unfiledDays), repositoryID, unfiledPage)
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
