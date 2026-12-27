package board

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// changedCells returns the cells whose sources changed outside Studio. The remainder of a partial
// import can also hold cells that only miss their first evidence, and those keep what they have.
func changedCells(left *link.ImportRemainder) []*web.ImportExtraChoice {
	return slices.DeleteFunc(slices.Clone(left.GetCells()), func(c *web.ImportExtraChoice) bool {
		return slices.ContainsFunc(left.UnaffectedCells, func(kept *web.ImportExtraChoice) bool { return kept.Part == c.Part && kept.Component == c.Component })
	})
}

// releaseInterface drops the captures, checks and empty declarations of the changed interface cells, and returns the
// accepted sprints that own them. The drawings stay in the repository, so a new capture keeps the
// changes that the owner made there. An item is usable again after its next declaration, which
// reads its source at the new commit.
func releaseInterface(ctx context.Context, tx *store.Tx, project string, changed []*web.ImportExtraChoice) ([]string, error) {
	var cells []string
	for _, cell := range changed {
		if cell.Part == web.ImportPart_IMPORT_PART_INTERFACE {
			cells = append(cells, cell.Component)
		}
	}
	if len(cells) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT s.id,s.goal,
 coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),''),
 EXISTS(SELECT 1 FROM ui_items i JOIN teams t ON t.id=i.inventory_team AND t.project_id=s.project_id
 WHERE i.inventory_project=s.project_id AND s.id=ANY(t.sprint_ids) AND i.cell=ANY($2)) OR EXISTS(SELECT 1 FROM import_empty_cells e WHERE e.project_id=s.project_id AND e.sprint_id=s.id AND e.cell=ANY($2))
 FROM sprints s WHERE s.project_id=$1 AND s.phase_id='done' ORDER BY s.number`, project, cells)
	if err != nil {
		return nil, err
	}
	type assignment struct {
		ID, Goal, Inventory string
		Owns                bool
	}
	accepted, err := pgx.CollectRows(rows, pgx.RowToStructByPos[assignment])
	if err != nil {
		return nil, err
	}
	var reopened []string
	for _, sprint := range accepted {
		if sprint.Owns || len(registrationTargets(sprint.Goal)) > 0 && showsCells(sprint.Inventory, cells) {
			reopened = append(reopened, sprint.ID)
		}
	}
	// The changed source can hold a first screen.
	if _, err = tx.Exec(ctx, "DELETE FROM import_empty_cells WHERE project_id=$1 AND cell=ANY($2)", project, cells); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE ui_items SET source_commit='',capture=NULL,checked=false
 WHERE inventory_project=$1 AND cell=ANY($2)`, project, cells)
	return reopened, err
}

// showsCells reports whether a sprint's inventory maps a screen to one of the cells. An inventory
// without a mapping names no owner, so its result can depend on any of them.
func showsCells(inventory string, cells []string) bool {
	paths, err := inventoryScreenPaths(inventory)
	if err != nil || len(paths) == 0 {
		return true
	}
	for _, owners := range paths {
		if slices.ContainsFunc(owners, func(cell string) bool { return slices.Contains(cells, cell) }) {
			return true
		}
	}
	return false
}
