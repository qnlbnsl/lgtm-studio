package projects

import (
	"context"
	"encoding/json"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// Only owner import actions construct a handoff. A general project start cannot
// opt in by naming a project, editing a goal or replaying a model reply.
type importHandoff struct {
	request, folder, head string
	items, parts          []string
	replacement           bool
}

func (i *importHandoff) save(ctx context.Context, tx *store.Tx, project string) error {
	data, err := json.Marshal(i.items)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE projects SET import_request_id=$2, import_deliverables=$3, import_start_commit=$4 WHERE id=$1`, project, i.request, string(data), i.head); err != nil {
		return err
	}
	for _, part := range roles.DiscoveryParts(i.parts) {
		if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part) VALUES($1,$2)", project, part); err != nil {
			return err
		}
	}
	return nil
}

// PublishImport allows only the main-branch review path. RequestMerge can
// otherwise merge a non-base branch immediately, which an import never needs.
func (s *Service) PublishImport(ctx context.Context, tx *store.Tx, repo, id string) error {
	p, ok, err := readMergeProject(ctx, tx, id, false)
	if err != nil || !ok || p.repositoryID != repo {
		return ErrMergeUnavailable
	}
	checkout, ok, err := p.checkout(ctx, tx)
	if err != nil || !ok || p.mergeTarget != checkout.baseBranch {
		return ErrMergeUnavailable
	}
	if p.direct {
		v, err := verifiedImport(ctx, tx, id)
		if err != nil {
			return err
		}
		if v != nil && !matchesImport(v, checkout.remote, p.mergeTarget, *p.branch) {
			return ErrMergeUnavailable
		}
	}
	if _, err = s.requestMerge(ctx, tx, repo, id, "", true); err != nil {
		return err
	}
	stored, ok, err := lockStoredMerge(ctx, tx, id)
	if err != nil || !ok || stored.phase != deliveryPush || stored.approved {
		return ErrMergeUnavailable
	}
	return nil
}

func (s *Service) SetImportBlocked(notify func(context.Context, *store.Tx, string) error) {
	s.importBlocked = notify
}

func (s *Service) SetImportPublished(notify func(context.Context, *store.Tx, string, string) error) {
	s.importPublished = notify
}

// SetImportMergeFetched reports when the machine of an import has the commit of its last merge.
func (s *Service) SetImportMergeFetched(notify func(context.Context, *store.Tx, string) error) {
	s.importMergeFetched = notify
}
