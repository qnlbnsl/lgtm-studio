package projects

import (
	"context"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// modelRevision keeps older project-only schema fixtures readable while the full server exposes
// each scope's local policy revision in its ordinary project and repository watches.
func modelRevision(ctx context.Context, q machines.Querier, kind, id string) (uint64, error) {
	var installed bool
	if err := q.QueryRow(ctx, `SELECT to_regclass('model_default_scopes') IS NOT NULL`).Scan(&installed); err != nil || !installed {
		return 0, err
	}
	var revision uint64
	err := q.QueryRow(ctx, `SELECT coalesce(max(revision),0) FROM model_default_scopes WHERE `+kind+`_id=$1`, id).Scan(&revision)
	return revision, err
}
func attachModelRevision(ctx context.Context, q machines.Querier, p *webv1.Project) error {
	revision, err := modelRevision(ctx, q, "project", p.Id)
	if err != nil {
		return err
	}
	p.ModelOverridesRevision = revision
	if p.Settings != nil {
		p.Settings.ModelOverridesRevision = revision
	}
	return nil
}
