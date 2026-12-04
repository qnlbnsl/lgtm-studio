package auth

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// SetWebsiteEnabled checks applied availability under the session lock before issuing a cookie.
// Call it before serving browser requests.
func (s *Sessions) SetWebsiteEnabled(check func(context.Context, *store.Tx) (bool, error)) {
	s.websiteEnabled = check
}

// ChangeWebsiteAccess saves deployment state and, when disabling, revokes all browser sessions in the same write.
func (s *Sessions) ChangeWebsiteAccess(ctx context.Context, apply func(context.Context, *store.Tx) (bool, error)) error {
	var removed []Verifier
	ending := false
	defer func() {
		if ending {
			s.endMu.Unlock()
		}
	}()
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := lockSessions(ctx, tx); err != nil {
			return err
		}
		disable, err := apply(ctx, tx)
		if err != nil || !disable {
			return err
		}
		rows, err := listSessions(ctx, tx)
		if err != nil || len(rows) == 0 {
			return err
		}
		s.lockEnding(&ending)
		for _, row := range rows {
			if err := removeSession(ctx, tx, row.verifier); err != nil {
				return err
			}
			removed = append(removed, row.verifier)
		}
		return nil
	})
	if ending && (err == nil || unknownOutcome(err)) {
		s.endLocked(removed...)
		for _, verifier := range removed {
			s.dropCachedSession(verifier)
		}
	}
	return err
}
