package importscope

import (
	"context"

	"github.com/jackc/pgx/v5"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Readiness is shared by the project snapshot, the lead's final draft and owner approval.
// Only the latest request for each choice counts. A cancelled question needs a replacement.
type Readiness struct {
	Direct, Confirmed, ExtrasPending, Waiting bool
}

func (r Readiness) Ready() bool { return !r.Direct || r.Confirmed && !r.ExtrasPending && !r.Waiting }

func Scope(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, project string) (Readiness, error) {
	var r Readiness
	err := q.QueryRow(ctx, "SELECT import_start_commit IS NOT NULL, import_scope_ready, import_extras='' FROM projects WHERE id=$1", project).Scan(&r.Direct, &r.Confirmed, &r.ExtrasPending)
	if err != nil || !r.Direct || r.ExtrasPending {
		return r, err
	}
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_discovery WHERE project_id=$1 AND state IN ('pending','working'))
 OR EXISTS (SELECT 1 FROM import_choices c LEFT JOIN requests r ON r.project_id=c.project_id AND r.id=c.request_id
  WHERE c.project_id=$1 AND (r.id IS NULL OR r.open OR r.outcome IS NULL OR r.outcome<>$2))`, project, int16(web.RequestOutcome_REQUEST_OUTCOME_ANSWERED)).Scan(&r.Waiting)
	return r, err
}
