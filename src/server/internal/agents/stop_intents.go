package agents

import (
	"context"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// putStopIntent is a stub of the test writer.
func (s *Service) putStopIntent(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, unknownStart bool, owner *string, requestedAt time.Time) error {
	return nil
}

// installStopCommand is a stub of the test writer.
func (s *Service) installStopCommand(ctx context.Context, tx *store.Tx, machineID, agentID, startID, commandID string) error {
	return nil
}

// retireStopCommand is a stub of the test writer.
func (s *Service) retireStopCommand(ctx context.Context, tx *store.Tx, machineID, agentID, startID, commandID string) error {
	return nil
}

// deleteStopIntent is a stub of the test writer.
func (s *Service) deleteStopIntent(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) error {
	return nil
}
