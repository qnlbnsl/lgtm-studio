package settings

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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

// Closings enforces the closing reports of sessions. Who owes one follows from the assignment:
//
//   - A worker, a reviewer or a team lead owes one report for its assignment from its first turn on.
//   - A project lead owes one when its project is finished.
//   - A repository agent and a chat owe one after an edit, a command or a change of the board of their
//     own. Nobody judges what a command changed.
//
// One request is one row with its own identifier,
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
	// worked is true when a report is owed that no request has taken over.
	worked bool
}

func (c closing) owed() bool { return c.id != "" || c.worked }

// lockRecording holds the recording preference for the rest of the write and reports it.
func lockRecording(ctx context.Context, tx *store.Tx) (enabled bool, err error) {
	err = tx.QueryRow(ctx, "SELECT enabled FROM session_report_settings WHERE id=1 FOR UPDATE").Scan(&enabled)
	return enabled, err
}

// readClosing reads the open request of an agent and whether it owes another one. found is false when
// recording is off, or when the role files no closing report.
func readClosing(ctx context.Context, q machines.Querier, agentID string) (c closing, found bool, err error) {
	err = q.QueryRow(ctx, `
SELECT coalesce(a.project_id,''), coalesce(p.repository_id,c.repository_id,''), a.active_turn,
    coalesce(o.id,''), coalesce(o.state,''), coalesce(o.reason,''), coalesce(o.attempts,0),
    EXISTS (SELECT 1 FROM session_work w WHERE w.agent_id=a.id)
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

// owe records that the agent owes a report, when the condition holds for the agent a. The turn must
// have begun while recording was on. A turn of zero is the running turn, or the last one of an idle
// agent. With recording off it keeps nothing.
func owe(ctx context.Context, tx *store.Tx, agentID string, turn int64, condition string, args ...any) error {
	owes := `
SELECT a.id FROM agents a JOIN session_report_settings s ON s.id=1 AND s.enabled
JOIN thread_items u ON u.agent_id=a.id AND u.number=CASE WHEN $2::bigint=0 THEN coalesce(a.active_turn,a.last_turn) ELSE $2 END
    AND coalesce(u.turn_opened_at,u.began_at)>=s.enabled_at
WHERE a.id=$1 AND ` + condition + ` AND NOT EXISTS (SELECT 1 FROM session_work w WHERE w.agent_id=a.id)`
	args = append([]any{agentID, turn}, args...)
	var due bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS ("+owes+")", args...).Scan(&due); err != nil || !due {
		return err
	}
	if _, err := lockRecording(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "INSERT INTO session_work (agent_id)"+owes+" ON CONFLICT DO NOTHING", args...)
	return err
}

const (
	assignedRole = "a.role IN ('team_lead','builder','test_writer','reviewer')"
	// ownWork holds for an agent without an assignment, outside the turn of a request. What such an
	// agent does in that turn belongs to the request.
	ownWork = `(a.role IN ('repository_chat','project_chat') OR a.role='lead' AND EXISTS (SELECT 1 FROM projects p WHERE p.id=a.project_id AND p.kind='repository'))
    AND NOT EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id=a.id AND o.ask_turn>=u.number)`
)

// Began records that a turn of the agent began. A worker owes the report of its assignment from
// then on, whatever it does, until a request took the obligation over.
func (*Closings) Began(ctx context.Context, tx *store.Tx, agentID string, turn int64) error {
	return owe(ctx, tx, agentID, turn, assignedRole+" AND NOT EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id=a.id AND o.current AND o.state<>'cancelled')")
}

// Assigned records that a worker got a new assignment, which owes a report of its own once it has a
// turn. The interrupted request of the assignment before it stays listed.
func (*Closings) Assigned(ctx context.Context, tx *store.Tx, agentID string) error {
	var before bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM session_closings WHERE agent_id=$1 AND current)", agentID).Scan(&before); err != nil || !before {
		return err
	}
	if _, err := lockRecording(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE session_closings SET current=false, reason=CASE WHEN reason='joined' THEN 'not_filed' ELSE reason END,
state=CASE WHEN state='interrupted' THEN 'unavailable' ELSE state END WHERE agent_id=$1 AND current`, agentID); err != nil {
		return err
	}
	return owe(ctx, tx, agentID, 0, assignedRole+" AND a.active_turn IS NOT NULL")
}

// Finished records that the project of a lead is finished.
func (*Closings) Finished(ctx context.Context, tx *store.Tx, agentID string) error {
	return owe(ctx, tx, agentID, 0, "a.role='lead'")
}

// Used records an edit or a command in a turn of an agent that may write.
func (*Closings) Used(ctx context.Context, tx *store.Tx, agentID string, turn int64) error {
	return owe(ctx, tx, agentID, turn, ownWork+" AND a.permission_level<>$3", int32(v1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY))
}

// ChangedBoard records a change of the board in the running turn of the agent.
func (*Closings) ChangedBoard(ctx context.Context, tx *store.Tx, agentID string) error {
	return owe(ctx, tx, agentID, 0, ownWork)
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
	c, found, err := lockClosing(ctx, tx, agentID)
	switch {
	case err != nil || !found || !c.owed():
		return ClosingSettled, "", err
	case c.state == "asked" && c.active != nil:
		return ClosingWaits, "", nil
	case c.state == "asked":
		return ClosingSettled, "", settle(ctx, tx, c.id, "unavailable", "not_delivered")
	case c.id != "" && c.attempts < maxClosingAttempts:
		return ClosingDue, c.id, nil
	case c.id != "":
		if err := settle(ctx, tx, c.id, "unavailable", c.reason); err != nil || !c.worked {
			return ClosingSettled, "", err
		}
	}
	id, err := store.NewID()
	return ClosingDue, id, err
}

// Asked records that the turn asks the request, and the deadline of the turn. closes is true when
// the agent stops after it. The request takes over what the agent owes.
func (*Closings) Asked(ctx context.Context, tx *store.Tx, agentID, id string, turn int64, closes bool) error {
	c, found, err := lockClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	if id, err = open(ctx, tx, agentID, id, c); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE session_closings SET state='asked', reason='', ask_turn=$2, deadline=$3, closes=$4,
attempts=attempts+1, updated_at=CURRENT_TIMESTAMP WHERE id=$1`, id, turn, time.Now().Add(closingWait), closes)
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
type FreePlace struct{ LeadID, Agent string }

// FreePlaces takes the waits whose place is free now, each once. A lead that waited for an agent and
// for room on its machine gets only the place of the agent. room is true when the machine may
// run another agent. An agent that ended keeps its place while it holds its folder, or while Studio
// resumes it. The caller holds the lock of the machine.
func (*Closings) FreePlaces(ctx context.Context, tx *store.Tx, machineID string, room bool) ([]FreePlace, error) {
	const free = ` FROM session_closing_waits AS w WHERE w.machine_id=$1 AND ` + waiting + ` AND (w.agent_id='' AND $2 OR w.agent_id<>'' AND NOT EXISTS (
    SELECT 1 FROM agents a WHERE a.id=w.agent_id AND (a.state NOT IN ('stopped','failed') OR a.holds_folder OR a.resume_mark IS NOT NULL)))`
	rows, err := tx.Query(ctx, "SELECT w.lead_id, coalesce((SELECT a.name FROM agents a WHERE a.id=w.agent_id),'')"+free+" ORDER BY w.lead_id, w.agent_id", machineID, room)
	if err != nil {
		return nil, err
	}
	places, err := pgx.CollectRows(rows, pgx.RowToStructByPos[FreePlace])
	if err != nil || len(places) == 0 {
		return nil, err
	}
	places = slices.DeleteFunc(places, func(place FreePlace) bool {
		return place.Agent == "" && slices.ContainsFunc(places, func(other FreePlace) bool { return other.LeadID == place.LeadID && other.Agent != "" })
	})
	_, err = tx.Exec(ctx, "DELETE"+free, machineID, room)
	return places, err
}

// PlacesGone takes every wait for a place on a removed machine, and returns the living leads.
func (*Closings) PlacesGone(ctx context.Context, tx *store.Tx, machineID string) ([]string, error) {
	rows, err := tx.Query(ctx, "SELECT DISTINCT w.lead_id FROM session_closing_waits w WHERE w.machine_id=$1 AND "+waiting+" ORDER BY w.lead_id", machineID)
	if err != nil {
		return nil, err
	}
	leads, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "DELETE FROM session_closing_waits WHERE machine_id=$1", machineID)
	return leads, err
}

// open returns the agent's open row. Without one it makes the row id, or a new one, which takes the
// agent's obligation over.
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

// readUnfiled lists the sessions without their report. A request that is under way, or that Studio
// asks once more after a message took its turn, is not one yet.
func readUnfiled(ctx context.Context, tx *store.ReadTx, repositoryID string, result *v1.ListSessionReportsResponse) error {
	rows, err := tx.Query(ctx, `
SELECT agent_id, project_id, repository_id, reason, updated_at FROM session_closings
WHERE state NOT IN ('asked','reported','no_lesson','cancelled') AND reason<>'joined' AND updated_at>=$1 AND ($2='' OR repository_id=$2)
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
