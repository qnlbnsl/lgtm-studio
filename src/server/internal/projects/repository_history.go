package projects

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AgentStartsApplied is a stub of the test writer for the fresh inventory cutoff.
func (s *Service) AgentStartsApplied(context.Context, *store.Tx, string, *linkv1.AgentStarts) error {
	return nil
}
