package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// MapConsentFunc reports whether the owner shared the saved Architecture map of a repository with
// agents. The app wires the Architecture part in, so that this part reads none of its tables.
type MapConsentFunc func(ctx context.Context, tx *store.Tx, repositoryID string) (bool, error)

// SetMapConsent installs the reader of the consent for the map tools. Call it once, before the
// service serves. Without it no start offers the map tools.
func (s *Service) SetMapConsent(read MapConsentFunc) {
	s.mapConsent = read
}

// MapToolsAtStart decides whether a start of an agent of the role in the project offers map_find,
// map_show and map_path (StartAgent.map_tools). It is the one decision for a new lead, an import
// lead, a new worker and a resume.
//
// The tools are offered only when a call would be answered at the start: the role is a lead, a team
// lead or a builder, the project meets the condition of MapToolRepository (a work project that is
// neither archived nor deleted and has a repository), and the owner shared that repository's map
// with agents. The roles and the consent come from the specification of 2026-12-18; that the
// offer follows the consent is a choice of the parity work of 2026-12-19 (issue 2447).
//
// The offer holds for the session that the start opens. A change of the consent reaches an agent
// at its next start or resume, and each call is checked again by MapToolRepository and by the
// Architecture part, so a running session whose consent was taken back has its calls refused.
func (s *Service) MapToolsAtStart(ctx context.Context, tx *store.Tx, projectID, role string) (bool, error) {
	if s.mapConsent == nil || !mapToolRole(role) || projectID == "" {
		return false, nil
	}
	var repositoryID string
	err := tx.QueryRow(ctx, `
SELECT p.repository_id FROM projects AS p
WHERE p.id = $1 AND NOT p.archived AND NOT p.deleted
    AND coalesce(p.kind, '') <> 'repository' AND p.repository_id IS NOT NULL`, projectID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.mapConsent(ctx, tx, repositoryID)
}
