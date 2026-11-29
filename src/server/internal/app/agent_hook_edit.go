package app

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
)

type agentHookEditKey struct{}

// withAgentHookEdit returns a startup context whose Agents registration first passes its hooks to edit.
func withAgentHookEdit(ctx context.Context, edit func(*link.PartHooks)) context.Context {
	return context.WithValue(ctx, agentHookEditKey{}, edit)
}

// agentHookEditFrom reads the edit from the startup context, or returns nil.
func agentHookEditFrom(ctx context.Context) func(*link.PartHooks) {
	edit, _ := ctx.Value(agentHookEditKey{}).(func(*link.PartHooks))
	return edit
}
