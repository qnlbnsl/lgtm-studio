package link

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ErrAgentStartsNotReady is a test writer's compile stub. Item 5 of the Link plan gives it its behavior.
var ErrAgentStartsNotReady = store.NewDomainError("Agent starts are not ready.")

// AllowAgentStart is a compile stub of the test writer. Item 5 replaces it with the locked readiness check.
func (*State) AllowAgentStart(context.Context, *store.Tx, string) (bool, error) {
	return false, nil
}
