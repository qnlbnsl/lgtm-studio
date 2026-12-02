package app

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
)

// endTestKeepers ends, in the test's cleanup, every keeper that a client of stateDir started. A
// keeper outlives its client by design, so a test that leaves one leaves a running process (issue
// 1863). A test registers it before the client's own cleanup, so that it runs after the client
// ended and before the test's folders go.
func endTestKeepers(t *testing.T, stateDir string) {
	t.Helper()
	t.Cleanup(func() {
		if runner.EndAgentsMain(stateDir) != 0 {
			t.Error("a keeper of the test did not end")
		}
	})
}
