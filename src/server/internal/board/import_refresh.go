package board

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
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
func releaseInterface(ctx context.Context, tx *store.Tx, project string, changed []*web.ImportExtraChoice, left *link.ImportRemainder) ([]string, error) {
	var cells []string
	for _, cell := range changed {
		if cell.Part == web.ImportPart_IMPORT_PART_INTERFACE {
			cells = append(cells, cell.Component)
		}
	}
	if len(cells) == 0 {
		return nil, nil
	}
	kept := left.GetUnaffectedUiKeys()
	if left.GetRevision() == "" {
		kept = nil
	}
	if kept == nil {
		kept = []string{} // A null array makes SQL ALL return unknown.
	}
	// A second assignment can review the same screens without owning the
	// drawing. Keep it closed only if all of its declared screen IDs survived.
	unchanged := map[string]bool{}
	if len(kept) > 0 {
		rows, err := tx.Query(ctx, `SELECT screen_ids,cell<>ALL($2) OR item_key=ANY($3) FROM ui_items
 WHERE inventory_project=$1 AND screen_ids<>''`, project, cells, kept)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var ids string
			var retained bool
			if err := rows.Scan(&ids, &retained); err != nil {
				rows.Close()
				return nil, err
			}
			for id := range strings.SplitSeq(ids, ",") {
				if _, seen := unchanged[id]; !seen || !retained {
					unchanged[id] = retained
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT s.id,s.goal,
 coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),''),
 EXISTS(SELECT 1 FROM ui_items i JOIN teams t ON t.id=i.inventory_team AND t.project_id=s.project_id
 WHERE i.inventory_project=s.project_id AND s.id=ANY(t.sprint_ids) AND i.cell=ANY($2) AND i.item_key<>ALL($3)) OR EXISTS(SELECT 1 FROM import_empty_cells e WHERE e.project_id=s.project_id AND e.sprint_id=s.id AND e.cell=ANY($2)),
 EXISTS(SELECT 1 FROM ui_items i JOIN teams t ON t.id=i.inventory_team AND t.project_id=s.project_id
 WHERE i.inventory_project=s.project_id AND s.id=ANY(t.sprint_ids) AND i.cell=ANY($2) AND i.item_key=ANY($3))
 FROM sprints s WHERE s.project_id=$1 AND s.phase_id='done' ORDER BY s.number`, project, cells, kept)
	if err != nil {
		return nil, err
	}
	type assignment struct {
		ID, Goal, Inventory string
		Owns, Retained      bool
	}
	accepted, err := pgx.CollectRows(rows, pgx.RowToStructByPos[assignment])
	if err != nil {
		return nil, err
	}
	var retainedComponents map[string]bool
	if slices.ContainsFunc(accepted, func(a assignment) bool { return len(acceptance.InventoryComponents(a.Inventory)) > 0 }) {
		retainedComponents, err = unchangedComponents(ctx, tx, project, cells, kept)
		if err != nil {
			return nil, err
		}
	}
	var reopened []string
	for _, sprint := range accepted {
		screens := inventoryScreens(sprint.Inventory)
		components := acceptance.InventoryComponents(sprint.Inventory)
		componentGap := slices.ContainsFunc(components, func(id string) bool { return !retainedComponents[id] })
		needsReview := slices.ContainsFunc(screens, func(id string) bool { return !unchanged[id] }) || len(screens)+len(components) == 0 && !sprint.Retained
		if sprint.Owns || len(registrationTargets(sprint.Goal)) > 0 && (componentGap || needsReview && showsCells(sprint.Inventory, cells)) {
			reopened = append(reopened, sprint.ID)
		}
	}
	// The changed source can hold a first screen.
	if _, err = tx.Exec(ctx, "DELETE FROM import_empty_cells WHERE project_id=$1 AND cell=ANY($2)", project, cells); err != nil {
		return nil, err
	}
	// A second refresh can interrupt an unverified replacement. Only a
	// passing capture may replace the last baseline for this drawing.
	const released = " WHERE inventory_project=$1 AND cell=ANY($2) AND item_key<>ALL($3)"
	if _, err = tx.Exec(ctx, `UPDATE ui_items SET prior_capture=capture,prior_checked=true,
 prior_source_commit=source_commit,prior_digest=valid_digest`+released+`
 AND source_commit<>'' AND capture IS NOT NULL AND valid_digest IS NOT NULL
 AND checked AND placement_ok AND interaction_ok AND visual_ok`, project, cells, kept); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE ui_items SET source_commit='',verified_through='',capture=NULL,checked=false,valid_digest=NULL`+released, project, cells, kept)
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

// A component assignment may rely on another team's drawing. Its demo ID
// must identify a recorded symbol whose every state survived the refresh.
func unchangedComponents(ctx context.Context, tx *store.Tx, project string, cells, kept []string) (map[string]bool, error) {
	var data []byte
	err := tx.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record link.RecordMocksRequest
	if proto.Unmarshal(data, &record) != nil {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT source_path,component_name,cell<>ALL($2) OR item_key=ANY($3)
 FROM ui_items WHERE inventory_project=$1 AND route=''`, project, cells, kept)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type symbol struct{ file, name string }
	current := map[symbol]bool{}
	for rows.Next() {
		var id symbol
		var retained bool
		if err := rows.Scan(&id.file, &id.name, &retained); err != nil {
			return nil, err
		}
		if _, seen := current[id]; !seen || !retained {
			current[id] = retained
		}
	}
	ids := map[string]bool{}
	for _, c := range record.Components {
		_, duplicate := ids[c.Id]
		ids[c.Id] = !duplicate && c.Name != "" && c.SourcePath != "" && current[symbol{c.SourcePath, c.Name}]
	}
	return ids, rows.Err()
}
