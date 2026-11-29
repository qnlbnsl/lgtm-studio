package app

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
)

// This file is a stub of the test writer for the repair of item 9 of the plan go-s5-server-agents,
// finding 1 of the review post-build-item-9. The existing seam beforeAgentHooks runs before the
// Agents registration and cannot remove a callback from the Agents block, so a test cannot
// otherwise reach the startup seal with a required owner callback absent.
//
// The builder replaces both bodies so that the edit travels in the startup context, and changes
// startup.run (or registerAgentHooks) so that the Agents block's complete PartHooks value is passed
// to the edit immediately before its RegisterPart call. A nil edit leaves startup unchanged.

// withAgentHookEdit returns a startup context whose Agents registration first passes its hooks to edit.
func withAgentHookEdit(ctx context.Context, edit func(*link.PartHooks)) context.Context {
	_ = edit // Stub of the test writer: the edit is not carried yet.
	return ctx
}

// agentHookEditFrom reads the edit from the startup context, or returns nil.
func agentHookEditFrom(ctx context.Context) func(*link.PartHooks) {
	_ = ctx // Stub of the test writer: no edit is read yet.
	return nil
}
