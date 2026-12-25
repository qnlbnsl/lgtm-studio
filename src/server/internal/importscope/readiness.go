package importscope

import (
	"context"

	"github.com/jackc/pgx/v5"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Readiness is shared by the project snapshot, the lead's final draft and owner approval.
// Only the latest request for each choice counts. A cancelled question needs a replacement, unless
// Extras decides about it.
type Readiness struct {
	Direct, Confirmed, ExtrasPending, Waiting, EnvironmentPending bool
}

func (r Readiness) Ready() bool {
	return !r.Direct || r.Confirmed && !r.ExtrasPending && !r.Waiting && !r.EnvironmentPending
}

func Scope(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, project string) (Readiness, error) {
	var r Readiness
	var raw string
	err := q.QueryRow(ctx, "SELECT import_start_commit IS NOT NULL, import_scope_ready, import_extras FROM projects WHERE id=$1", project).Scan(&r.Direct, &r.Confirmed, &raw)
	r.ExtrasPending = raw == ""
	if err != nil || !r.Direct || r.ExtrasPending {
		return r, err
	}
	// Finish selects the preview paths. Only the environment answer authorizes
	// running the app, even when all of its dependencies are already present.
	extras, err := DecodeExtras(raw)
	if err != nil {
		return r, err
	}
	for _, cell := range extras.Cells {
		if cell.Timing == web.ImportExtraChoice_TIMING_NOW && cell.Part == web.ImportPart_IMPORT_PART_INTERFACE {
			if err := q.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM import_options
            WHERE project_id=$1 AND setup_policy IN ('prepare','manual','skip'))`, project).Scan(&r.EnvironmentPending); err != nil {
				return r, err
			}
			break
		}
	}
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_discovery WHERE project_id=$1 AND state IN ('pending','working'))
 OR EXISTS (SELECT 1 FROM import_choices c LEFT JOIN requests r ON r.project_id=c.project_id AND r.id=c.request_id
  WHERE c.project_id=$1 AND (r.open OR c.kind IN ('products','environment') AND (r.id IS NULL OR r.outcome IS NULL OR r.outcome<>$2)))`, project, int16(web.RequestOutcome_REQUEST_OUTCOME_ANSWERED)).Scan(&r.Waiting)
	return r, err
}

// MapSettled reports whether the architecture map of an import is complete, or the owner went on
// without it. The owner's import choices come after that. An import without the map has nothing to wait for.
func MapSettled(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, project string) (settled bool, err error) {
	err = q.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM import_discovery
 WHERE project_id=$1 AND part='architecture' AND state NOT IN ('mapped','reused','skipped'))`, project).Scan(&settled)
	return settled, err
}
