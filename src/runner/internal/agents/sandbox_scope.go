package agents

import (
	"crypto/rand"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// nameGuardScope assigns a private unit name to this guard invocation, even on a keeper handover.
func nameGuardScope(box *sandboxLaunch) *sandbox.Scope {
	if box == nil || box.Scope == nil || box.Scope.Systemctl == "" {
		return nil
	}
	box.Scope.Unit = "lgtm-agent-" + rand.Text() + ".scope"
	return box.Scope
}
