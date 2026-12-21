package mockups

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Check the combined record before resolving objects or storing a revision.
// Ordinary mockups and repository-level records do not require component links.
func importLinks(ctx context.Context, tx *store.Tx, project string, record *linkv1.RecordMocksRequest) (string, error) {
	if project == "" {
		return "", nil
	}
	rows, err := tx.Query(ctx, `SELECT s.goal FROM sprints s JOIN projects p ON p.id=s.project_id
 WHERE p.id=$1 AND p.import_request_id IS NOT NULL ORDER BY s.number`, project)
	if err != nil {
		return "", err
	}
	goals, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	screens := map[string]bool{}
	for _, screen := range record.Screens {
		screens[screen.Id] = true
	}
	var linked, standalone bool
	complete := true
	for _, goal := range goals {
		checks := acceptance.Checks("import", goal, "")
		hasLinked, hasStandalone := acceptance.ComponentChecks(checks)
		linked = linked || hasLinked
		standalone = standalone || hasStandalone
		for _, check := range checks {
			if id := acceptance.Tag(check, "screen"); id != "" && !screens[id] {
				complete = false
			}
			if count, err := strconv.Atoi(acceptance.Tag(check, "screens")); err == nil && count > len(screens) {
				complete = false
			}
		}
	}
	if !linked && !standalone {
		return "", nil
	}
	var ids map[string]bool
	if standalone {
		ids, err = importscope.StandaloneComponents(ctx, tx, project)
		if err != nil {
			return "", err
		}
	}
	return acceptance.ComponentCoverage(record, complete && (!linked || len(screens) > 0), ids), nil
}
