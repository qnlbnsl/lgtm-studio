package projects

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// SettleRepositoryCommand is a stub of the test writer.
func (s *Service) SettleRepositoryCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	return nil
}
