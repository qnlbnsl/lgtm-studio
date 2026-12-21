package importscope

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// StandaloneComponents limits the exception to screen links to the identifiers
// inventoried under an approved standalone check. The combined record may also
// contain components from other teams that still need their screen links.
func StandaloneComponents(ctx context.Context, q machines.Querier, project string) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT s.goal,coalesce((SELECT text FROM sprint_outputs
 WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),'')
 FROM sprints s WHERE s.project_id=$1`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var goal, inventory string
		if err := rows.Scan(&goal, &inventory); err != nil {
			return nil, err
		}
		if _, standalone := acceptance.ComponentChecks(acceptance.Checks("import", goal, "")); standalone {
			for _, id := range acceptance.InventoryComponents(inventory) {
				ids[id] = true
			}
		}
	}
	return ids, rows.Err()
}
