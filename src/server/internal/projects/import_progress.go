package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
)

// ImportExtras uses the same saved settings as WatchProjects. An undecided
// project and an explicitly saved empty grid are different decisions.
func ImportExtras(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, projectID string) (*webv1.ImportExtras, error) {
	var raw string
	err := q.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id = $1", projectID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return importscope.DecodeExtras(raw)
}
