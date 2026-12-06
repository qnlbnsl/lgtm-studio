package agents

import (
	"context"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// OpeningStepsFunc returns the message with the steps of the phase that the agent's project is in
// now, from the project's kept workflow, with the phase's name, when the agent is the project's
// lead. It is nil for any other agent and for a project without a stage. The app wires the Board
// part in.
type OpeningStepsFunc func(ctx context.Context, tx *store.Tx, agentID string) (*webv1.PhaseSteps, error)

// SetOpeningSteps installs the source of the steps that a project lead hears when it opens a fresh
// session (issue 1894). Without it such a lead hears its goal alone.
func (s *Service) SetOpeningSteps(steps OpeningStepsFunc) {
	s.openingSteps = steps
}

// leadOpeningSteps returns the steps that a lead hears after its goal in a fresh session.
func (s *Service) leadOpeningSteps(ctx context.Context, tx *store.Tx, agentID string) (*webv1.PhaseSteps, error) {
	if s.openingSteps == nil {
		return nil, nil
	}
	return s.openingSteps(ctx, tx, agentID)
}
