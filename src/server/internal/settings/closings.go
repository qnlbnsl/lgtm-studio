package settings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	// maxClosingAttempts bounds the prompts of one request. Studio asks once more when a message of
	// somebody or the end of the session interrupted the first prompt.
	maxClosingAttempts = 2
	// closingWait is how long an agent may take for the turn of its closing report. The session then
	// closes without a report, and Studio shows the reason.
	closingWait = 5 * time.Minute
	// unfiledDays is how long Studio shows a session without its report.
	unfiledDays = 30
	unfiledPage = 50
)

// ClosingRequest is the message that asks an agent for its closing report. It does not say that
// recording is on, because the owner can switch it off while the message is under way.
const ClosingRequest = "This session is about to close. Call submit_session_report once now. " +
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

// Closings enforces the closing reports of sessions. An agent owes one only when the profile that its
// assignment pinned has the tool of the report with its permission. When it owes one follows from its
// place in the workflow (workflow.DutyOf):
//
//   - An agent of a step, a worker, a reviewer or a team lead owes a report for each assignment from
//     its first turn on.
//   - The lead of a workflow with phases owes one when its project is finished.
//   - A repository agent and a chat owe one after an edit, a command or a change of the board of their
//     own. Nobody judges what a command changed.
//
// Each assignment and each stretch of work is a record of its own. One request covers every record
// that waits when Studio asks for the first time, and names them. Work that comes later waits for
// another request. A request is one row with its own identifier, which travels with the agent's turn
// and comes back with the report. Studio accepts a report only for a request that is open, so an
// answer never settles other work. With recording off, it asks for nothing and keeps nothing. Every
// method that decides about a report locks the recording preference first, so that a change of it
// never overtakes the decision.
type Closings struct{}

type closing struct {
	project, repository string
	active              *int64
	// id, state, reason and attempts belong to the oldest open row, or are empty.
	id, state, reason string
	attempts          int
	// worked is true when work waits that no request covers.
	worked bool
}

// waits holds for a record w of work that has begun and that no request covers.
const waits = "w.closing_id='' AND w.first_turn IS NOT NULL"

func (c closing) owed() bool { return c.id != "" || c.worked }

// lockRecording holds the recording preference for the rest of the write and reports it.
func lockRecording(ctx context.Context, tx *store.Tx) (enabled bool, err error) {
	err = tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id=1 FOR UPDATE").Scan(&enabled)
	return enabled, err
}

// readClosing reads the oldest open request of an agent and whether it owes another one. found is
// false when recording is off, or when the agent's profile files no closing report.
func readClosing(ctx context.Context, q machines.Querier, agentID string) (c closing, found bool, err error) {
	err = q.QueryRow(ctx, `
SELECT coalesce(a.project_id,''), coalesce(p.repository_id,c.repository_id,''), a.active_turn,
    coalesce(o.id,''), coalesce(o.state,''), coalesce(o.reason,''), coalesce(o.attempts,0),
    EXISTS (SELECT 1 FROM session_work w WHERE w.agent_id=a.id AND `+waits+`)
FROM session_report_settings s JOIN agents a ON a.id=$1
LEFT JOIN projects p ON p.id=a.project_id LEFT JOIN chats c ON c.agent_id=a.id
LEFT JOIN session_closings o ON o.id=(SELECT i.id FROM session_closings i WHERE i.agent_id=a.id AND i.state IN ('asked','interrupted')
    ORDER BY i.state, i.id LIMIT 1)
WHERE s.id=1 AND s.enabled AND NOT a.chat_retired`, agentID).
		Scan(&c.project, &c.repository, &c.active, &c.id, &c.state, &c.reason, &c.attempts, &c.worked)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	duty, err := workflow.DutyOf(ctx, q, agentID)
	return c, err == nil && duty.Report != workflow.NoReport, err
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

// owe records a stretch of work of an agent with the duty, when the condition holds. The turn must
// have begun while recording was on. A turn of zero is the running turn, or the last one of an idle
// agent. With recording off it keeps nothing.
func owe(ctx context.Context, tx *store.Tx, agentID string, duty workflow.ReportDuty, turn int64, condition string, args ...any) error {
	from := `
FROM agents a JOIN session_report_settings s ON s.id=1 AND s.enabled
JOIN thread_items u ON u.agent_id=a.id AND u.number=CASE WHEN $2::bigint=0 THEN coalesce(a.active_turn,a.last_turn) ELSE $2 END
    AND coalesce(u.turn_opened_at,u.began_at)>=s.enabled_at
WHERE a.id=$1` + condition + ` AND NOT EXISTS (SELECT 1 FROM session_work w WHERE w.agent_id=a.id AND ` + waits + `)`
	args = append([]any{agentID, turn}, args...)
	var due bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1"+from+")", args...).Scan(&due); err != nil || !due {
		return err
	}
	if has, err := workflow.DutyOf(ctx, tx, agentID); err != nil || has.Report != duty {
		return err
	}
	if _, err := lockRecording(ctx, tx); err != nil {
		return err
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO session_work (id,agent_id,first_turn) SELECT $"+strconv.Itoa(len(args)+1)+", a.id, u.number"+from, append(args, id)...)
	return err
}

// outsideRequest holds for a turn u of an agent a that no request asked. What an agent without an
// assignment does in the turn of a request belongs to that request.
const outsideRequest = " AND NOT EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id=a.id AND o.ask_turn>=u.number)"

// Began records that a turn of the agent began, which is the first turn of every assignment that had
// none. An agent of a step gets one record for each attempt of a step. A worker whose assignment came
// before recording was switched on gets a record without a name.
func (*Closings) Began(ctx context.Context, tx *store.Tx, agentID string, turn int64) error {
	var enabled bool
	if err := tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id=1").Scan(&enabled); err != nil || !enabled {
		return err
	}
	duty, err := workflow.DutyOf(ctx, tx, agentID)
	if err != nil || duty.Report != workflow.ReportAssignment {
		return err
	}
	unknown := `
FROM agents a JOIN session_report_settings s ON s.id=1 AND s.enabled WHERE a.id=$1 AND NOT EXISTS (
    SELECT 1 FROM session_work w JOIN thread_items u ON u.agent_id=w.agent_id AND u.number=w.first_turn
    WHERE w.agent_id=a.id AND w.step=$2 AND ($2<>'' OR coalesce(u.turn_opened_at,u.began_at)>=s.enabled_at))`
	var due bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM session_work WHERE agent_id=$1 AND first_turn IS NULL) OR EXISTS (SELECT 1"+unknown+")", agentID, duty.Step).
		Scan(&due); err != nil || !due {
		return err
	}
	if _, err := lockRecording(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE session_work SET first_turn=$2, step=$3, name=CASE WHEN name='' THEN $4 ELSE name END WHERE agent_id=$1 AND first_turn IS NULL",
		agentID, turn, duty.Step, duty.StepName); err != nil {
		return err
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO session_work (id,agent_id,step,name,first_turn) SELECT $3, a.id, $2, $4, $5::bigint"+unknown, agentID, duty.Step, id, duty.StepName, turn)
	return err
}

// Assigned records a new assignment of a worker. The task may be empty. The running turn is its first
// one. A worker that was started without a task and claims one in its first turn has one assignment.
func (*Closings) Assigned(ctx context.Context, tx *store.Tx, agentID, taskID string) error {
	if duty, err := workflow.DutyOf(ctx, tx, agentID); err != nil || duty.Report != workflow.ReportAssignment {
		return err
	}
	if enabled, err := lockRecording(ctx, tx); err != nil || !enabled {
		return err
	}
	var name string
	if taskID != "" {
		var sprint, number int
		if err := tx.QueryRow(ctx, "SELECT s.number, t.number, t.title FROM tasks t JOIN sprints s ON s.id=t.sprint_id WHERE t.id=$1", taskID).
			Scan(&sprint, &number, &name); err != nil {
			return err
		}
		name = fmt.Sprintf("%d.%d %s", sprint, number, name)
	}
	tag, err := tx.Exec(ctx, `UPDATE session_work SET name=$2 WHERE agent_id=$1 AND name='' AND closing_id=''
AND (first_turn IS NULL OR first_turn=(SELECT active_turn FROM agents WHERE id=$1))`, agentID, name)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO session_work (id,agent_id,name,first_turn) SELECT $2, a.id, $3, (SELECT u.number FROM thread_items u
    WHERE u.agent_id=a.id AND u.number=a.active_turn AND coalesce(u.turn_opened_at,u.began_at)>=s.enabled_at)
FROM agents a JOIN session_report_settings s ON s.id=1 WHERE a.id=$1`, agentID, id, name)
	return err
}

// Finished records that the project of a lead is finished.
func (*Closings) Finished(ctx context.Context, tx *store.Tx, agentID string) error {
	return owe(ctx, tx, agentID, workflow.ReportProject, 0, "")
}

// Used records an edit or a command in a turn of an agent that may write.
func (*Closings) Used(ctx context.Context, tx *store.Tx, agentID string, turn int64) error {
	return owe(ctx, tx, agentID, workflow.ReportWork, turn, outsideRequest+" AND a.permission_level<>$3", int32(v1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY))
}

// ChangedBoard records a change of the board in the running turn of the agent.
func (*Closings) ChangedBoard(ctx context.Context, tx *store.Tx, agentID string) error {
	return owe(ctx, tx, agentID, workflow.ReportWork, 0, outsideRequest)
}

// Files reports whether the agent files closing reports at all.
func (*Closings) Files(ctx context.Context, q machines.Querier, agentID string) (bool, error) {
	duty, err := workflow.DutyOf(ctx, q, agentID)
	return duty.Report != workflow.NoReport, err
}

// Owes reports whether a request of the agent's closing report is due now. It changes nothing.
func (*Closings) Owes(ctx context.Context, q machines.Querier, agentID string) (bool, error) {
	c, found, err := readClosing(ctx, q, agentID)
	return err == nil && found && c.owed() && c.state != "asked", err
}

// Next decides whether the session of an idle agent may close. A request whose turn is gone never
// reached the agent, because the end of its turn settles every request that did. With ClosingDue it
// returns the identifier of the request to ask. An interrupted request keeps its identifier.
func (*Closings) Next(ctx context.Context, tx *store.Tx, agentID string) (ClosingStep, string, error) {
	for {
		c, found, err := lockClosing(ctx, tx, agentID)
		switch {
		case err != nil || !found || !c.owed():
			return ClosingSettled, "", err
		case c.state == "asked" && c.active != nil:
			return ClosingWaits, "", nil
		case c.state == "asked":
			err = settle(ctx, tx, c.id, "unavailable", "not_delivered")
		case c.id != "" && c.attempts < maxClosingAttempts:
			return ClosingDue, c.id, nil
		case c.id != "":
			err = settle(ctx, tx, c.id, "unavailable", c.reason)
		default:
			id, err := store.NewID()
			return ClosingDue, id, err
		}
		if err != nil {
			return ClosingSettled, "", err
		}
	}
}

// maxNamed bounds the assignments that the message of a request names. The rest is counted.
const maxNamed = 40

// Text is the message of a request that Next returned. It names the assignments that the request
// covers.
func (*Closings) Text(ctx context.Context, q machines.Querier, agentID, id string) (string, error) {
	rows, err := q.Query(ctx, `SELECT w.name FROM session_work w WHERE w.agent_id=$1 AND (w.closing_id=$2
    OR `+waits+` AND NOT EXISTS (SELECT 1 FROM session_closings WHERE id=$2 AND attempts>0)) ORDER BY w.first_turn, w.id`, agentID, id)
	if err != nil {
		return "", err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if names = assignments(names); len(names) == 0 {
		return ClosingRequest, nil
	}
	rest := ""
	if more := len(names) - maxNamed; more > 0 {
		names, rest = names[:maxNamed], fmt.Sprintf("\n- %d more", more)
	}
	for i, name := range names {
		if name == "" {
			names[i] = "The work without a task on the board"
		}
	}
	return ClosingRequest + " Your one answer covers this work:\n- " + strings.Join(names, "\n- ") + rest, nil
}

// assignments leaves out the name of a single work without one, which says nothing.
func assignments(names []string) []string {
	if len(names) == 1 && names[0] == "" {
		return nil
	}
	return names
}

// Asked records that the turn asks the request, and the deadline of the turn. closes is true when
// the agent stops after it. The first prompt fixes the work that the request covers.
func (*Closings) Asked(ctx context.Context, tx *store.Tx, agentID, id string, turn int64, closes bool) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	// An assignment whose message has not reached the agent does not begin with the request.
	if _, err := tx.Exec(ctx, "UPDATE session_work SET first_turn=NULL WHERE agent_id=$1 AND closing_id='' AND first_turn=$2", agentID, turn); err != nil {
		return err
	}
	if c.id == "" || c.attempts == 0 {
		if id, err = cover(ctx, tx, agentID, id, c); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE session_closings SET state='asked', reason='', ask_turn=$2, deadline=$3, closes=$4,
attempts=attempts+1, updated_at=CURRENT_TIMESTAMP WHERE id=$1`, id, turn, time.Now().Add(closingWait), closes)
	return err
}

// NotAsked closes the session of an agent that cannot be asked, for the reason.
func (*Closings) NotAsked(ctx context.Context, tx *store.Tx, agentID, reason string) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	return settleAll(ctx, tx, agentID, c, "unavailable", reason)
}

// settleAll gives every open request of the agent, and all work that no request covers, one state and
// reason. No work disappears without a record.
func settleAll(ctx context.Context, tx *store.Tx, agentID string, c closing, state, reason string) error {
	if c.worked {
		if _, err := cover(ctx, tx, agentID, "", c); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, "UPDATE session_closings SET state=$2, reason=$3, updated_at=CURRENT_TIMESTAMP WHERE agent_id=$1 AND state IN ('asked','interrupted')", agentID, state, reason)
	return err
}

// MachineRemoved ends every request of the agents of a removed machine. No turn of them ends any
// more, and none of them is resumed. A saved report stays.
func (*Closings) MachineRemoved(ctx context.Context, tx *store.Tx, machineID string) error {
	if _, err := lockRecording(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE session_closings SET deadline=NULL WHERE deadline IS NOT NULL AND agent_id IN (SELECT id FROM agents WHERE machine_id=$1)", machineID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT a.id FROM agents a WHERE a.machine_id=$1 AND (EXISTS (SELECT 1 FROM session_work w WHERE w.agent_id=a.id AND `+waits+`)
    OR EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id=a.id AND o.state IN ('asked','interrupted'))) ORDER BY a.id`, machineID)
	if err != nil {
		return err
	}
	agents, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, agentID := range agents {
		c, _, err := readClosing(ctx, tx, agentID)
		if err != nil {
			return err
		}
		if err := settleAll(ctx, tx, agentID, c, "missing", "machine_removed"); err != nil {
			return err
		}
	}
	return nil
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

// TurnEnded settles a request whose turn ended. joined is true when another message joined the turn.
// It may have taken the place of the report, so Studio asks once more when the session closes the next
// time. No other request is asked again, because its session is about to close.
func (c *Closings) TurnEnded(ctx context.Context, tx *store.Tx, id string, outcome linkv1.TurnOutcome, joined bool) error {
	if _, err := lockRecording(ctx, tx); err != nil {
		return err
	}
	var asked bool
	var reason string
	var attempts int
	if err := tx.QueryRow(ctx, "UPDATE session_closings SET deadline=NULL WHERE id=$1 RETURNING state='asked', reason, attempts", id).
		Scan(&asked, &reason, &attempts); err != nil || !asked {
		return err
	}
	if joined && attempts < maxClosingAttempts {
		return settle(ctx, tx, id, "interrupted", "joined")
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
	if !found || resumes && c.state != "asked" {
		return nil
	}
	if resumes {
		return settle(ctx, tx, c.id, "interrupted", state)
	}
	return settleAll(ctx, tx, agentID, c, "interrupted", state)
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
		`DELETE FROM session_work WHERE NOT EXISTS (SELECT 1 FROM session_closings o
    WHERE o.id=session_work.closing_id AND o.state IN ('reported','no_lesson'))`,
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

// AwaitPlace records that a lead waits for a place on the machine: until the agent has ended, or, with
// an empty agent, until the machine may run another one. The caller holds the lock of that machine and
// calls FreePlaces before the write ends, so that no place becomes free unseen.
func (*Closings) AwaitPlace(ctx context.Context, tx *store.Tx, machineID, agentID, leadID string) error {
	_, err := tx.Exec(ctx, "INSERT INTO session_closing_waits (machine_id,agent_id,lead_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", machineID, agentID, leadID)
	return err
}

// GotPlace ends the wait of a lead for any place on the machine where its worker got one.
func (*Closings) GotPlace(ctx context.Context, tx *store.Tx, leadID, workerID string) error {
	_, err := tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE lead_id=$1 AND agent_id='' AND machine_id=(SELECT machine_id FROM agents WHERE id=$2)", leadID, workerID)
	return err
}

// waiting holds for a wait w whose lead can hear about it. The wait of an ended lead lasts until the
// lead is resumed.
const waiting = "EXISTS (SELECT 1 FROM agents l WHERE l.id=w.lead_id AND l.state NOT IN ('stopped','failed'))"

// WaitedMachines lists the machines on which a living lead waits for a place.
func (*Closings) WaitedMachines(ctx context.Context, q machines.Querier) ([]string, error) {
	rows, err := q.Query(ctx, "SELECT DISTINCT w.machine_id FROM session_closing_waits w WHERE "+waiting+" ORDER BY w.machine_id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// FreePlace is a place that a lead waited for. Agent is the name of the agent that held it, or empty
// when the machine has room again.
type FreePlace struct{ LeadID, AgentID, Agent string }

// FreePlaces lists the waits whose place is free now. Heard ends each of them. A lead that waited for
// an agent and for room on its machine gets only the place of the agent. room is true when the machine
// may run another agent. An agent that ended keeps its place while it holds its folder, or while Studio
// resumes it. The caller holds the lock of the machine.
func (*Closings) FreePlaces(ctx context.Context, tx *store.Tx, machineID string, room bool) ([]FreePlace, error) {
	rows, err := tx.Query(ctx, `SELECT w.lead_id, w.agent_id, coalesce((SELECT a.name FROM agents a WHERE a.id=w.agent_id),'')
FROM session_closing_waits w WHERE w.machine_id=$1 AND `+waiting+` AND (w.agent_id='' AND $2 OR w.agent_id<>'' AND NOT EXISTS (
    SELECT 1 FROM agents a WHERE a.id=w.agent_id AND (a.state NOT IN ('stopped','failed') OR a.holds_folder OR a.resume_mark IS NOT NULL)))
ORDER BY w.lead_id, w.agent_id`, machineID, room)
	if err != nil {
		return nil, err
	}
	places, err := pgx.CollectRows(rows, pgx.RowToStructByPos[FreePlace])
	if err != nil {
		return nil, err
	}
	agents := map[string]bool{}
	for _, place := range places {
		agents[place.LeadID] = agents[place.LeadID] || place.AgentID != ""
	}
	return slices.DeleteFunc(places, func(place FreePlace) bool { return place.AgentID == "" && agents[place.LeadID] }), nil
}

// Heard ends the wait of a lead that is told of the place in this write, and with room also its wait
// for any place on the machine.
func (*Closings) Heard(ctx context.Context, tx *store.Tx, machineID string, place FreePlace, room bool) error {
	_, err := tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE machine_id=$1 AND lead_id=$2 AND (agent_id=$3 OR agent_id='' AND $4)", machineID, place.LeadID, place.AgentID, room)
	return err
}

// PlacesGone lists the leads that wait for a place on a removed machine. HeardGone ends their waits.
// The wait of an ended lead lasts until the lead is resumed. A lead is resumed only on its own machine,
// so every wait of an ended lead of the removed machine ends here, also one for another machine.
func (*Closings) PlacesGone(ctx context.Context, tx *store.Tx, machineID string) ([]string, error) {
	if _, err := tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE lead_id IN (SELECT id FROM agents WHERE machine_id=$1 AND state IN ('stopped','failed'))", machineID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT DISTINCT w.lead_id FROM session_closing_waits w WHERE w.machine_id=$1 AND "+waiting+" ORDER BY w.lead_id", machineID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// HeardGone ends the waits of a lead that is told in this write that the machine was removed.
func (*Closings) HeardGone(ctx context.Context, tx *store.Tx, machineID, leadID string) error {
	_, err := tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE machine_id=$1 AND lead_id=$2", machineID, leadID)
	return err
}

// cover links the waiting work of the agent to a request, which is the open row that was never asked,
// or a new row with the id.
func cover(ctx context.Context, tx *store.Tx, agentID, id string, c closing) (string, error) {
	if c.id != "" && c.attempts == 0 {
		id = c.id
	} else {
		if id == "" {
			var err error
			if id, err = store.NewID(); err != nil {
				return "", err
			}
		}
		if _, err := tx.Exec(ctx, "INSERT INTO session_closings (id,agent_id,project_id,repository_id,state) VALUES ($1,$2,$3,$4,'interrupted')",
			id, agentID, c.project, c.repository); err != nil {
			return "", err
		}
	}
	_, err := tx.Exec(ctx, "UPDATE session_work AS w SET closing_id=$2 WHERE w.agent_id=$1 AND "+waits, agentID, id)
	return id, err
}

// settle gives a row its state and reason. The deadline of its turn stays.
func settle(ctx context.Context, tx *store.Tx, id, state, reason string) error {
	_, err := tx.Exec(ctx, "UPDATE session_closings SET state=$2, reason=$3, updated_at=CURRENT_TIMESTAMP WHERE id=$1", id, state, reason)
	return err
}

var unfiledReasons = map[string]v1.UnfiledReason{
	"not_filed":       v1.UnfiledReason_UNFILED_REASON_NOT_FILED,
	"refused":         v1.UnfiledReason_UNFILED_REASON_REFUSED,
	"turn_failed":     v1.UnfiledReason_UNFILED_REASON_TURN_FAILED,
	"cancelled":       v1.UnfiledReason_UNFILED_REASON_CANCELLED,
	"usage_limit":     v1.UnfiledReason_UNFILED_REASON_USAGE_LIMIT,
	"not_delivered":   v1.UnfiledReason_UNFILED_REASON_NOT_DELIVERED,
	"stopped":         v1.UnfiledReason_UNFILED_REASON_STOPPED,
	"failed":          v1.UnfiledReason_UNFILED_REASON_FAILED,
	"no_answer":       v1.UnfiledReason_UNFILED_REASON_NO_ANSWER,
	"machine_removed": v1.UnfiledReason_UNFILED_REASON_MACHINE_REMOVED,
}

// readUnfiled lists the sessions without their report. A request that is under way, or that Studio
// asks once more after a message took its turn, is not one yet.
func readUnfiled(ctx context.Context, tx *store.ReadTx, repositoryID string, result *v1.ListSessionReportsResponse) error {
	rows, err := tx.Query(ctx, `
SELECT id, agent_id, project_id, repository_id, reason, updated_at FROM session_closings
WHERE state NOT IN ('asked','reported','no_lesson','cancelled') AND reason<>'joined' AND updated_at>=$1 AND ($2='' OR repository_id=$2)
ORDER BY updated_at DESC, agent_id, id LIMIT $3`, time.Now().AddDate(0, 0, -unfiledDays), repositoryID, unfiledPage)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		r := &v1.UnfiledSessionReport{}
		var id, reason string
		var at time.Time
		if err := rows.Scan(&id, &r.AgentId, &r.ProjectId, &r.RepositoryId, &reason, &at); err != nil {
			return err
		}
		r.Reason, r.RecordedAt = unfiledReasons[reason], timestamppb.New(at)
		result.Unfiled, ids = append(result.Unfiled, r), append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	covered, err := readAssignments(ctx, tx, ids)
	for i, id := range ids {
		result.Unfiled[i].Assignments = covered[id]
	}
	return err
}

// readAssignments reads the names of the assignments that each request covers. The identifier of a
// closing report is the one of its request.
func readAssignments(ctx context.Context, tx *store.ReadTx, ids []string) (map[string][]string, error) {
	rows, err := tx.Query(ctx, "SELECT closing_id, name FROM session_work WHERE closing_id = ANY($1) ORDER BY first_turn, id", ids)
	if err != nil {
		return nil, err
	}
	covered := map[string][]string{}
	var id, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		covered[id] = append(covered[id], name)
		return nil
	}); err != nil {
		return nil, err
	}
	for id, names := range covered {
		covered[id] = assignments(names)
	}
	return covered, nil
}
