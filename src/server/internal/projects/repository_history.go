package projects

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AgentStartsApplied closes deferred creations that retained replay did not settle.
// Link calls it under the authenticated machine's lock after accepting fresh inventory.
func (s *Service) AgentStartsApplied(ctx context.Context, tx *store.Tx, machineID string, _ *linkv1.AgentStarts) error {
	_, err := tx.Exec(ctx, `
UPDATE folder_operations
SET state = 'unknown', failure = 'unknown', deferred_outcome = NULL,
    retention_started_at = clock_timestamp()
WHERE machine_id = $1 AND kind = 'create' AND state = 'open' AND deferred_outcome IS NOT NULL`, machineID)
	return err
}
