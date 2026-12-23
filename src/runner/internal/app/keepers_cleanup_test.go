package app

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
)

// endTestKeepers ends, in the test's cleanup, every keeper that a runner of stateDir started. A
// keeper outlives its runner by design, so a test that leaves one leaves a running process (issue
// 1863). A test registers it before the runner's own cleanup, so that it runs after the runner
// ended and before the test's folders go.
func endTestKeepers(t *testing.T, stateDir string) {
	t.Helper()
	t.Cleanup(func() {
		if agents.EndAgentsMain(stateDir) != 0 {
			t.Error("a keeper of the test did not end")
		}
	})
}
