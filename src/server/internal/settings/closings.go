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
	// maxClosingAttempts bounds the requests for one closing report. After the last one the session
	// closes without a report, and Studio shows the reason.
	maxClosingAttempts = 3
	// closingRetryAfter is the wait after the first request that did not reach a report. The wait
	// grows with each attempt.
	closingRetryAfter = 10 * time.Minute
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
	// ClosingWaits keeps the session open. A request runs, or the next one is not due yet.
	ClosingWaits
	// ClosingDue asks the agent for its report.
	ClosingDue
)

// Closings enforces the closing reports of sessions. The row of a stretch of work is the one key
// that a request, a report and a recovery share, so a repeated call never makes a second obligation.
// With recording off, it asks for nothing and keeps nothing.
type Closings struct{}

type closing struct {
	project, repository, state, reason string
	from, last                         int64
	active                             *int64
	askTurn                            int64
	attempts                           int
	retry                              *time.Time
	open, worked                       bool
}

// readClosing reads the open stretch of an agent, or the stretch that began after the last settled
// one. found is false when recording is off, or when the role files no closing report. Reading,
// searching and answering a question are no work to report. The chats count only changes and
// commands, because their calls of Studio's own tools are mostly lookups.
func readClosing(ctx context.Context, q machines.Querier, agentID string) (closing, bool, error) {
	var c closing
	err := q.QueryRow(ctx, `
SELECT coalesce(a.project_id,''), coalesce(p.repository_id,c.repository_id,''), a.last_turn, a.active_turn,
    coalesce(o.state,''), coalesce(o.reason,''), coalesce(o.ask_turn,0), coalesce(o.attempts,0), o.retry_at, o.agent_id IS NOT NULL,
    coalesce(o.from_turn, (SELECT max(d.through_turn) FROM session_closings d WHERE d.agent_id=a.id), 0)
FROM session_report_settings s JOIN agents a ON a.id=$1
LEFT JOIN projects p ON p.id=a.project_id LEFT JOIN chats c ON c.agent_id=a.id
LEFT JOIN session_closings o ON o.agent_id=a.id AND o.state IN ('asked','waiting','interrupted')
WHERE s.id=1 AND s.enabled AND NOT a.chat_retired
AND a.role IN ('lead','team_lead','builder','test_writer','reviewer','repository_chat','project_chat')`, agentID).
		Scan(&c.project, &c.repository, &c.last, &c.active, &c.state, &c.reason, &c.askTurn, &c.attempts, &c.retry, &c.open, &c.from)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, false, nil
	}
	if err != nil || c.open {
		return c, err == nil, err
	}
	err = q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM thread_items i JOIN agents a ON a.id=i.agent_id
WHERE i.agent_id=$1 AND i.turn>$2 AND i.kind='tools' AND i.began_at>=(SELECT enabled_at FROM session_report_settings WHERE id=1)
AND (i.tool_kind IN ($3,$4,$5,$6) OR i.tool_kind=$7 AND a.role NOT IN ('repository_chat','project_chat')))`, agentID, c.from,
		int32(linkv1.ToolKind_TOOL_KIND_EDIT), int32(linkv1.ToolKind_TOOL_KIND_DELETE), int32(linkv1.ToolKind_TOOL_KIND_MOVE),
		int32(linkv1.ToolKind_TOOL_KIND_EXECUTE), int32(linkv1.ToolKind_TOOL_KIND_OTHER)).Scan(&c.worked)
	return c, true, err
}

// Owes reports whether a request of the agent's closing report is due now. It changes nothing.
func (*Closings) Owes(ctx context.Context, q machines.Querier, agentID string) (bool, error) {
	c, found, err := readClosing(ctx, q, agentID)
	if err != nil || !found {
		return false, err
	}
	return c.open && (c.retry == nil || !c.retry.After(time.Now())) || !c.open && c.worked, nil
}

// Next decides whether the session of an idle agent may close. An open request of an idle agent
// never reached it, because the end of its turn settles every request that did.
func (*Closings) Next(ctx context.Context, tx *store.Tx, agentID string) (ClosingStep, error) {
	c, found, err := readClosing(ctx, tx, agentID)
	switch {
	case err != nil || !found:
		return ClosingSettled, err
	case !c.open && !c.worked:
		return ClosingSettled, nil
	case !c.open:
		return ClosingDue, nil
	case c.active != nil:
		return ClosingWaits, nil
	case c.state == "asked":
		return ClosingWaits, retryClosing(ctx, tx, agentID, c, "not_delivered")
	case c.attempts >= maxClosingAttempts:
		return ClosingSettled, closeWithout(ctx, tx, agentID, "unavailable", c.reason)
	case c.retry != nil && c.retry.After(time.Now()):
		return ClosingWaits, nil
	}
	return ClosingDue, nil
}

// Asked records the request that opened the turn.
func (*Closings) Asked(ctx context.Context, tx *store.Tx, agentID string, turn int64) error {
	c, found, err := readClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO session_closings (agent_id,from_turn,through_turn,project_id,repository_id,state,ask_turn,attempts)
VALUES ($1,$2,$3,$4,$5,'asked',$3,1)
ON CONFLICT (agent_id,from_turn) DO UPDATE SET state='asked', reason='', through_turn=$3, ask_turn=$3, retry_at=NULL,
attempts=session_closings.attempts+1, updated_at=CURRENT_TIMESTAMP`, agentID, c.from, turn, c.project, c.repository)
	return err
}

// NotAsked records that a request could not be sent for the reason.
func (*Closings) NotAsked(ctx context.Context, tx *store.Tx, agentID, reason string) error {
	c, found, err := readClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	if !c.open {
		if err := openClosing(ctx, tx, agentID, c); err != nil {
			return err
		}
	}
	c.attempts++
	if _, err := tx.Exec(ctx, "UPDATE session_closings SET attempts=attempts+1 WHERE agent_id=$1 AND state IN ('asked','waiting','interrupted')", agentID); err != nil {
		return err
	}
	return retryClosing(ctx, tx, agentID, c, reason)
}

// RequestTurn reports whether the turn is a request of the agent's closing report.
func (*Closings) RequestTurn(ctx context.Context, q machines.Querier, agentID string, turn int64) (bool, error) {
	var asked bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM session_closings WHERE agent_id=$1 AND ask_turn=$2)", agentID, turn).Scan(&asked)
	return asked, err
}

// TurnEnded settles the request of a turn that ended. A finished turn without a report is not asked
// again, because the agent had its chance. A turn that could not finish is asked again a few times.
func (*Closings) TurnEnded(ctx context.Context, tx *store.Tx, agentID string, turn int64, outcome linkv1.TurnOutcome) error {
	c, found, err := readClosing(ctx, tx, agentID)
	if err != nil || !found || c.state != "asked" || c.askTurn != turn {
		return err
	}
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
		if c.reason == "refused" {
			return retryClosing(ctx, tx, agentID, c, "refused")
		}
		return closeWithout(ctx, tx, agentID, "missing", "not_filed")
	case linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED:
		return closeWithout(ctx, tx, agentID, "missing", "cancelled")
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		return retryClosing(ctx, tx, agentID, c, "usage_limit")
	}
	return retryClosing(ctx, tx, agentID, c, "turn_failed")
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
	c, found, err := readClosing(ctx, tx, agentID)
	if err != nil || !found || !c.open && !c.worked || resumes && c.state != "asked" {
		return err
	}
	if !c.open {
		if err := openClosing(ctx, tx, agentID, c); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE session_closings SET state='interrupted', reason=$2, retry_at=NULL, updated_at=CURRENT_TIMESTAMP
WHERE agent_id=$1 AND state IN ('asked','waiting','interrupted')`, agentID, state)
	return err
}

func openClosing(ctx context.Context, tx *store.Tx, agentID string, c closing) error {
	_, err := tx.Exec(ctx, `
INSERT INTO session_closings (agent_id,from_turn,through_turn,project_id,repository_id,state) VALUES ($1,$2,$3,$4,$5,'waiting')`,
		agentID, c.from, c.last, c.project, c.repository)
	return err
}

func retryClosing(ctx context.Context, tx *store.Tx, agentID string, c closing, reason string) error {
	if c.attempts >= maxClosingAttempts {
		return closeWithout(ctx, tx, agentID, "unavailable", reason)
	}
	_, err := tx.Exec(ctx, `UPDATE session_closings SET state='waiting', reason=$2, retry_at=$3, updated_at=CURRENT_TIMESTAMP
WHERE agent_id=$1 AND state IN ('asked','waiting','interrupted')`, agentID, reason, time.Now().Add(time.Duration(c.attempts)*closingRetryAfter))
	return err
}

func closeWithout(ctx context.Context, tx *store.Tx, agentID, state, reason string) error {
	_, err := tx.Exec(ctx, `UPDATE session_closings SET state=$2, reason=$3, retry_at=NULL, updated_at=CURRENT_TIMESTAMP
WHERE agent_id=$1 AND state IN ('asked','waiting','interrupted')`, agentID, state, reason)
	return err
}

// settleClosing settles the agent's work through its current turn with a saved report, asked for or
// not. It also answers for the earlier stretches of the agent that closed without one.
func settleClosing(ctx context.Context, tx *store.Tx, agentID, state string) error {
	c, found, err := readClosing(ctx, tx, agentID)
	if err != nil || !found {
		return err
	}
	turn := c.last
	if c.active != nil {
		turn = *c.active
	}
	tag, err := tx.Exec(ctx, `UPDATE session_closings SET state=$2, reason='', retry_at=NULL, updated_at=CURRENT_TIMESTAMP,
through_turn=CASE WHEN state IN ('asked','waiting','interrupted') THEN $3 ELSE through_turn END
WHERE agent_id=$1 AND state NOT IN ('reported','no_lesson')`, agentID, state, turn)
	if err != nil || c.open && tag.RowsAffected() > 0 || c.from >= turn {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO session_closings (agent_id,from_turn,through_turn,project_id,repository_id,state) VALUES ($1,$2,$3,$4,$5,$6)`,
		agentID, c.from, turn, c.project, c.repository, state)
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
}

// readUnfiled lists the sessions without their report. A request that is under way is not one yet.
func readUnfiled(ctx context.Context, tx *store.ReadTx, repositoryID string, result *v1.ListSessionReportsResponse) error {
	rows, err := tx.Query(ctx, `
SELECT agent_id, project_id, repository_id, reason, state='waiting', updated_at FROM session_closings
WHERE state NOT IN ('asked','reported','no_lesson') AND updated_at>=$1 AND ($2='' OR repository_id=$2)
ORDER BY updated_at DESC, agent_id, from_turn DESC LIMIT $3`, time.Now().AddDate(0, 0, -unfiledDays), repositoryID, unfiledPage)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		r := &v1.UnfiledSessionReport{}
		var reason string
		var at time.Time
		if err := rows.Scan(&r.AgentId, &r.ProjectId, &r.RepositoryId, &reason, &r.Pending, &at); err != nil {
			return err
		}
		r.Reason, r.RecordedAt = unfiledReasons[reason], timestamppb.New(at)
		result.Unfiled = append(result.Unfiled, r)
	}
	return rows.Err()
}
