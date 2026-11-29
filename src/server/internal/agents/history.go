package agents

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func saveDeferredSettlement(ctx context.Context, tx *store.Tx, machineID, commandID string, target settlementTarget, outcome link.SettlementOutcome) error {
	_, err := tx.Exec(ctx, `
INSERT INTO agent_deferred_settlements (machine_id, command_id, agent_id, start_id, turn, kind, outcome)
VALUES ($1, $2, $3, $4, NULLIF($5::bigint, 0), $6, $7)
ON CONFLICT (machine_id, command_id) DO NOTHING`, machineID, commandID, target.agentID, target.startID, target.turn, target.kind, outcome)
	return err
}

type deferredSettlement struct {
	settlementTarget
	outcome link.SettlementOutcome
}

// applyDeferredSettlements is called after fresh inventory reconciles liveness under the machine lock.
func (s *Service) applyDeferredSettlements(ctx context.Context, tx *store.Tx, machineID string) error {
	// Apply terminal prompt effects before uncertainty, and ordinary cancellations before history cancellations.
	rows, err := tx.Query(ctx, `
SELECT agent_id, start_id, COALESCE(turn, 0), kind, outcome
FROM agent_deferred_settlements
WHERE machine_id = $1
ORDER BY agent_id, start_id, turn NULLS FIRST, CASE
    WHEN kind = 'start_agent' THEN 0
    WHEN kind = 'prompt' AND outcome <> 'history_restored' THEN 1
    WHEN kind = 'prompt' THEN 2
    WHEN outcome <> 'history_restored' THEN 3
    ELSE 4
END, command_id`, machineID)
	if err != nil {
		return err
	}
	effects, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (deferredSettlement, error) {
		var effect deferredSettlement
		err := row.Scan(&effect.agentID, &effect.startID, &effect.turn, &effect.kind, &effect.outcome)
		return effect, err
	})
	if err != nil || len(effects) == 0 {
		return err
	}
	for _, effect := range effects {
		if err := s.applySettlement(ctx, tx, machineID, effect.settlementTarget, effect.outcome, true); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, "DELETE FROM agent_deferred_settlements WHERE machine_id = $1", machineID)
	return err
}
