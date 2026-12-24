package agents

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A program that reported CLOSING for a change of run mode releases its start by a deadline. The
// replacement starts only on the release report. Past the deadline, the sweep sends the exact start
// a stop that keeps its checkout, and it tries again at each later deadline, so a change never
// waits without a bound. Item X4 of the interactive parity design, first review.

// markClosing records that the program of the start closes, with the deadline of its release.
func (s *Service) markClosing(ctx context.Context, tx *store.Tx, id, startID string) error {
	_, err := tx.Exec(ctx, `
UPDATE agents SET handoff_stop_id = NULL, handoff_release_start = $2, handoff_release_stops = 0,
    handoff_release_by = transaction_timestamp() + $3::bigint * interval '1 microsecond'
WHERE id = $1`, id, startID, s.limits.Stop.Microseconds())
	return err
}

// closingConfirmed says whether the program of the start reported CLOSING. A failed command of
// such a start does not fail the change: the program is closing, and the deadline bounds it.
func closingConfirmed(ctx context.Context, tx *store.Tx, id, startID string) (bool, error) {
	var confirmed bool
	err := tx.QueryRow(ctx, `
SELECT coalesce(handoff_release_start = $2 AND start_id = $2, false) FROM agents WHERE id = $1`, id, startID).Scan(&confirmed)
	return confirmed, err
}

// closingDeadlineMachines is the part of the sweep's query that finds the machines of changes
// whose closing program is past its deadline.
const closingDeadlineMachines = `
SELECT machine_id FROM agents
WHERE handoff_mode IS NOT NULL AND NOT writer_closed AND start_id = handoff_release_start
    AND handoff_release_by <= COALESCE($1::timestamptz, statement_timestamp())`

// changeReleaseStops is how many stops a change sends its closing start. Item X4, second review.
const changeReleaseStops = 3

// sweepClosingChanges sends each closing start past its deadline a stop that keeps its checkout, and
// sets the next deadline. After the deadline of the last stop, the change errors with
// causeReleaseUnconfirmed and sends nothing more. The writer fence stays, and the start stays the
// agent's start, so its release is applied whenever the runner reports it.
func (s *Service) sweepClosingChanges(ctx context.Context, tx *store.Tx, machineID string, checkedAt time.Time) error {
	rows, err := tx.Query(ctx, `
SELECT id, start_id, handoff_release_stops FROM agents
WHERE machine_id = $1 AND handoff_mode IS NOT NULL AND NOT writer_closed AND start_id = handoff_release_start
    AND handoff_release_by <= $2
ORDER BY id`, machineID, checkedAt)
	if err != nil {
		return err
	}
	type closing struct {
		AgentID, StartID string
		Stops            int
	}
	overdue, err := pgx.CollectRows(rows, pgx.RowToStructByPos[closing])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "change of the run mode", overdue, func(lead closing) string { return lead.AgentID }, func(tx *store.Tx, lead closing) error {
		if lead.Stops >= changeReleaseStops {
			c, err := readModeState(ctx, tx, lead.AgentID)
			if err != nil {
				return err
			}
			if err := s.failChange(ctx, tx, machineID, lead.AgentID, c, causeReleaseUnconfirmed); err != nil {
				return err
			}
			return nil
		}
		commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
			Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: lead.AgentID, StartId: lead.StartID, KeepCheckout: true}},
		}, s.limits.Stop)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE agents SET handoff_stop_id = $2, handoff_release_stops = handoff_release_stops + 1,
    handoff_release_by = $3::timestamptz + $4::bigint * interval '1 microsecond'
WHERE id = $1`, lead.AgentID, commandID, checkedAt, s.limits.Stop.Microseconds()); err != nil {
			return err
		}
		return nil
	})
}
