package app

import (
	"os"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
)

// TestMain lets the test binary serve as the guard helper of the normal client, which starts
// its own executable with the agent-guard role.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "agent-guard" {
		os.Exit(runner.GuardMain())
	}
	// The normal client's helper is its own program, so the test program also serves as a keeper.
	if len(os.Args) == 2 && os.Args[1] == runner.KeeperRole {
		os.Exit(runner.KeeperMain())
	}
	os.Exit(m.Run())
}
