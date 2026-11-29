package agents

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AgentStartsApplied is a stub of the test writer. Item 6 of the Agents plan implements it.
func (s *Service) AgentStartsApplied(context.Context, *store.Tx, string, *linkv1.AgentStarts) error {
	return nil
}

// AllowAgentStart is a stub of the test writer. Item 6 of the Agents plan implements it.
func (s *Service) AllowAgentStart(context.Context, *store.Tx, string) (bool, error) {
	return false, nil
}
