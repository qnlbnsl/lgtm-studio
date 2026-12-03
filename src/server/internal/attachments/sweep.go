package attachments

import (
	"context"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Sweep deletes every attachment that no message named and that is older than the part's
// lifetime of an unsent attachment, with its parts. It returns how many it deleted. A sent
// attachment lives as long as its thread.
func (s *Service) Sweep(ctx context.Context) (int64, error) {
	var deleted int64
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `
DELETE FROM attachments
WHERE sent_item IS NULL AND created_at < transaction_timestamp() - make_interval(secs => $1::double precision)`,
			s.limits.Unsent.Seconds())
		deleted = tag.RowsAffected()
		return err
	})
	return deleted, err
}

// RunSweep sweeps at once and then at each interval until ctx ends. A failed sweep is reported and
// tried again at the next interval.
func (s *Service) RunSweep(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(s.limits.Sweep)
	defer ticker.Stop()
	for {
		if _, err := s.Sweep(ctx); err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
