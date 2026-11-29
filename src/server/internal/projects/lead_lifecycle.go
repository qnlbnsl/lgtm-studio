package projects

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RecordLeadBranch is a stub of the test writer.
func (s *Service) RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error {
	return nil
}

// ReleaseLeadFolder is a stub of the test writer.
func (s *Service) ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error {
	return nil
}
