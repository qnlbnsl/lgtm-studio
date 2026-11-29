package app

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// agentAppSeams is a stub of the test writer for the composition observations.
type agentAppSeams struct {
	beforeAgentHooks func(*link.State) error
	afterAgentSweep  func(*store.Store)
}

// withAgentAppSeams is a stub of the test writer. It leaves startup unchanged.
func withAgentAppSeams(ctx context.Context, _ agentAppSeams) context.Context {
	return ctx
}
