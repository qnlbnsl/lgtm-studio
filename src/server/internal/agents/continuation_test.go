package agents

import (
	"context"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Exercise continuation validation at the transport boundary in fixtures
// that only migrate the Agents and model policy tables.
func (s *Service) testContinuation(ctx context.Context, tx *store.Tx, machine, lead, worker, text string) (DeliveredMessage, error) {
	return s.deliverStored(ctx, tx, machine, worker, MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, AgentID: lead, Binding: ModelContinuation(ctx)}, text, true)
}
