package agents

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// StopProjectAgents stops every living agent of a project in the caller's write, as the owner's
// Stop does: it records the owner's stop of each agent and sends it when the machine can receive
// it. A stop waits for a machine that is away. It takes the lock of each agent's machine in the
// order of the machines, so the caller locks no repository before it. An agent of a removed machine
// has ended already. The removal of a repository stops the agents of the repository's own project
// with it (issue 1537).
func (s *Service) StopProjectAgents(ctx context.Context, tx *store.Tx, projectID string) error {
	rows, err := tx.Query(ctx, `
SELECT machine_id FROM agents WHERE project_id = $1 AND state NOT IN ('failed', 'stopped') UNION SELECT machine_id FROM projects WHERE id = $1`, projectID)
	if err != nil {
		return err
	}
	machineIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	slices.Sort(machineIDs)
	for _, machineID := range machineIDs {
		if _, err := s.registry.Lock(ctx, tx, machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
			return err
		}
	}
	// No waiting start follows the stop. The project's lead whose first start waits ends here too.
	if s.Workflows != nil {
		if err := s.Workflows.CancelWaiting(ctx, tx, projectID); err != nil {
			return err
		}
	}
	for _, machineID := range machineIDs {
		machine, err := s.registry.Lock(ctx, tx, machineID)
		if errors.Is(err, machines.ErrNoMachine) {
			continue
		}
		if err != nil {
			return err
		}
		// Every report of the machine takes its lock, so the agents are read again under it.
		rows, err := tx.Query(ctx, `
SELECT id, start_id, state, active_turn FROM agents
WHERE project_id = $1 AND machine_id = $2 AND state NOT IN ('failed', 'stopped')
ORDER BY id`, projectID, machineID)
		if err != nil {
			return err
		}
		living, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (actionLead, error) {
			var lead actionLead
			err := row.Scan(&lead.agentID, &lead.startID, &lead.state, &lead.activeTurn)
			return lead, err
		})
		if err != nil {
			return err
		}
		for _, lead := range living {
			if err := s.stopByOwner(ctx, tx, machine, lead); err != nil {
				return err
			}
		}
	}
	if s.CancelImportMap != nil {
		return s.CancelImportMap(ctx, tx, projectID)
	}
	return nil
}
