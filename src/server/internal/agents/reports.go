package agents

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyAgentStarted is a stub of the test writer.
func (s *Service) ApplyAgentStarted(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarted) error {
	return nil
}

// ApplyAgentStartFailed is a stub of the test writer.
func (s *Service) ApplyAgentStartFailed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStartFailed) error {
	return nil
}

// ApplyTurnEnded is a stub of the test writer.
func (s *Service) ApplyTurnEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.TurnEnded) error {
	return nil
}

// ApplyAgentEnded is a stub of the test writer.
func (s *Service) ApplyAgentEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentEnded) error {
	return nil
}

// RunChanged is a stub of the test writer.
func (s *Service) RunChanged(ctx context.Context, tx *store.Tx, change link.RunChange) error {
	return nil
}
