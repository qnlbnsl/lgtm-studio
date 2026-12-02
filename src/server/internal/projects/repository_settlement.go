package projects

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// SettleRepositoryCommand applies a Link outcome for a folder command.
func (s *Service) SettleRepositoryCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	command := settlement.Command
	if command.GetLookAtFolder() != nil {
		return s.SettleCommand(ctx, tx, settlement.MachineID, command.GetId(), string(settlement.Outcome))
	}
	if command.GetMergeBranch() != nil {
		return s.settleMerge(ctx, tx, settlement)
	}
	if command.GetReadBranchLog() != nil {
		return s.settleBranchLog(ctx, tx, settlement)
	}
	creation := command.GetMakeRepository()
	if creation == nil {
		return nil
	}
	if settlement.DeferForAgentStarts {
		_, err := tx.Exec(ctx, `
UPDATE folder_operations SET deferred_outcome = $4
WHERE id = $1 AND command_id = $2 AND machine_id = $3 AND kind = 'create' AND state = 'open'`,
			creation.GetOperationId(), command.GetId(), settlement.MachineID, settlement.Outcome)
		return err
	}

	var state, failure string
	switch settlement.Outcome {
	case link.OutcomeExpired, link.OutcomeUnsupported:
		state, failure = "failed", "not_taken"
	case link.OutcomeDone, link.OutcomeFailed, link.OutcomeInterrupted, link.OutcomeTimedOut, link.OutcomeHistoryRestored:
		state, failure = "unknown", "unknown"
	default:
		return nil
	}

	var id string
	err := tx.QueryRow(ctx, `
SELECT id FROM folder_operations
WHERE id = $1 AND command_id = $2 AND machine_id = $3 AND kind = 'create' AND state = 'open'
FOR UPDATE`, creation.GetOperationId(), command.GetId(), settlement.MachineID).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return finishRepositoryOperation(ctx, tx, id, state, nil, &failure)
}

// finishRepositoryOperation stores a terminal result after the caller locks the creation row.
func finishRepositoryOperation(ctx context.Context, tx *store.Tx, id, state string, reply []byte, failure *string) error {
	_, err := tx.Exec(ctx, `
UPDATE folder_operations
SET state = $2, reply = $3, failure = $4, deferred_outcome = NULL,
    retention_started_at = COALESCE(retention_started_at, clock_timestamp())
WHERE id = $1`, id, state, reply, failure)
	return err
}
