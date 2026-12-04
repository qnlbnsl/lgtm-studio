package usage

import (
	"context"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	windowlessQuotaPeriod = time.Hour
	quotaSweepInterval    = 30 * time.Second
)

// setWindowlessQuota applies a quota rejection or a completed turn to the sign-in's shared account.
func setWindowlessQuota(ctx context.Context, tx *store.Tx, signInID, harness string, denied bool) error {
	id := SignInSlotID(signInID)
	tag, err := tx.Exec(ctx, `
UPDATE usage_accounts SET denied = $3,
    observed_at = CASE WHEN $3 AND (
        NOT denied OR observed_at <= clock_timestamp() - $4::double precision * interval '1 second'
    ) THEN clock_timestamp() ELSE observed_at END
WHERE id = $1 AND account_id = $2 AND signed_in AND harness = $5 AND (denied OR $3)`,
		id, windowlessAccountID(signInID), denied, windowlessQuotaPeriod.Seconds(), harness)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordAccount(ctx, tx, id, store.Saved)
}

func expireWindowlessQuota(ctx context.Context, tx *store.Tx) error {
	// The digest matches windowlessAccountID. A collection refresh covers every expired row.
	tag, err := tx.Exec(ctx, `
UPDATE usage_accounts SET denied = false
WHERE denied AND observed_at <= clock_timestamp() - $1::double precision * interval '1 second'
  AND id LIKE $2 AND id = machine_id AND account_id = encode(sha256(convert_to(id, 'UTF8')), 'hex')`,
		windowlessQuotaPeriod.Seconds(), signInSlotPrefix+"%")
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordAccount(ctx, tx, accountRefreshKey, store.Saved)
}

// RunQuotaSweep publishes expired denials to open usage watches until the server stops.
func (s *Service) RunQuotaSweep(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(quotaSweepInterval)
	defer ticker.Stop()
	for {
		if err := s.store.Write(ctx, expireWindowlessQuota); err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
