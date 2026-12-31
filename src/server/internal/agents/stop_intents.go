package agents

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

var errStopCommandInstall = store.NewDomainError("The stop command could not be installed.")

// stopOwnerFinished attributes the stop of an agent whose work is over. Nobody asked for that stop, so the
// runner may refuse it, and the stop of anybody else takes its place.
const stopOwnerFinished = "finished"
const stopOwnerUpdate = "harness_update"

func (i *stopIntent) updating() bool {
	return i != nil && i.ownerRequestedBy != nil && *i.ownerRequestedBy == stopOwnerUpdate
}

// stopRetry is how long an agent stays after its runner refused such a stop, before the server asks again.
const stopRetry = time.Minute

type stopIntent struct {
	ownerRequestedBy *string
	requestedAt      time.Time
	unknownStart     bool
	commandID        *string
	keepCheckout     bool
}

func (i *stopIntent) mayRefuse() bool {
	return i.finished() || i.updating()
}

func (i *stopIntent) finished() bool {
	return i != nil && i.ownerRequestedBy != nil && *i.ownerRequestedBy == stopOwnerFinished
}

// readStopIntent reads one intent under the caller's machine lock.
func readStopIntent(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (*stopIntent, error) {
	var intent stopIntent
	err := tx.QueryRow(ctx, `
SELECT owner_requested_by, requested_at, unknown_start, command_id, keep_checkout FROM agent_stop_intents
WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3`, machineID, agentID, startID).
		Scan(&intent.ownerRequestedBy, &intent.requestedAt, &intent.unknownStart, &intent.commandID, &intent.keepCheckout)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &intent, nil
}

// Stopping excludes an update because an in-flight tool must still be able to finish.
func Stopping(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (bool, error) {
	intent, err := readStopIntent(ctx, tx, machineID, agentID, startID)
	return intent != nil && !intent.updating(), err
}

// stopRequestTime reads the request time of a stop intent. The database clock owns
// requested_at: every writer takes the database's time of its own write, which is the clock that
// the sweep reads too, and never the clock of the server process.
func stopRequestTime(ctx context.Context, tx *store.Tx) (time.Time, error) {
	var at time.Time
	err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&at)
	return at, err
}

// stopRank orders the requests for a stop. The stop of a finished agent gives way to a pause, and a
// pause to the request of anybody else.
func stopRank(owner *string) int {
	switch {
	case owner == nil:
		return 0
	case *owner == stopOwnerUpdate:
		return 1
	case *owner == stopOwnerFinished:
		return 2
	case *owner == stopOwnerPaused:
		return 3
	default:
		return 4
	}
}

// putStopIntent preserves the original intent unless the new request ranks above it. The command of a
// stop that the runner may refuse then gives way to one that it cannot refuse. The caller holds the
// machine's lock.
func (s *Service) putStopIntent(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, unknownStart bool, owner *string, requestedAt time.Time) error {
	earlier, err := readStopIntent(ctx, tx, machineID, agentID, startID)
	if err != nil {
		return err
	}
	if earlier == nil {
		_, err = tx.Exec(ctx, `
INSERT INTO agent_stop_intents (
    machine_id, agent_id, start_id, unknown_start, owner_requested_by, requested_at
) VALUES ($1, $2, $3, $4, $5, $6)`,
			machineID, agentID, startID, unknownStart, owner, requestedAt)
		return err
	}
	if stopRank(owner) <= stopRank(earlier.ownerRequestedBy) {
		return nil
	}
	if _, err = tx.Exec(ctx, `
UPDATE agent_stop_intents SET owner_requested_by = $4, requested_at = $5
WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3`, machineID, agentID, startID, owner, requestedAt); err != nil {
		return err
	}
	if !earlier.mayRefuse() || earlier.commandID == nil {
		return nil
	}
	return s.commands.ReplaceCommand(ctx, tx, machineID, *earlier.commandID, false)
}

// keepStoppedCheckout says whether the stop of a start leaves its checkout, and saves a yes. The
// owner looks at what an agent under a revoked version did, so its checkout stays, as it does when the
// caller asks for it. A yes is never taken back.
func (s *Service) keepStoppedCheckout(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, keep bool) (bool, error) {
	if !keep && s.Workflows != nil {
		var err error
		if keep, err = workflow.Revoked(ctx, tx, agentID); err != nil {
			return false, err
		}
	}
	err := tx.QueryRow(ctx, `
UPDATE agent_stop_intents SET keep_checkout = keep_checkout OR $4
WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3 RETURNING keep_checkout`, machineID, agentID, startID, keep).Scan(&keep)
	return keep, err
}

// installStopCommand pairs a newly queued command with an intent that has no unsettled attempt.
func (s *Service) installStopCommand(ctx context.Context, tx *store.Tx, machineID, agentID, startID, commandID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE agent_stop_intents SET command_id = $4
WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3 AND command_id IS NULL`,
		machineID, agentID, startID, commandID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errStopCommandInstall
	}
	return nil
}

// retireStopCommand clears the pointer only for its own settlement.
func (s *Service) retireStopCommand(ctx context.Context, tx *store.Tx, machineID, agentID, startID, commandID string) error {
	_, err := tx.Exec(ctx, `
UPDATE agent_stop_intents SET command_id = NULL
WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3 AND command_id = $4`,
		machineID, agentID, startID, commandID)
	return err
}

// deleteStopIntent removes the exact tuple confirmed by cleanup.
func (s *Service) deleteStopIntent(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) error {
	var unknown bool
	err := tx.QueryRow(ctx, `
DELETE FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3
RETURNING unknown_start`, machineID, agentID, startID).Scan(&unknown)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !unknown) {
		return nil
	}
	if err != nil {
		return err
	}
	// The cleanup of an unknown start may open the start gate.
	return recordMachineFinalLeads(ctx, tx, machineID)
}
