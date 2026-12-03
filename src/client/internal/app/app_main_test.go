package app

import (
	"os"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
)

// TestMain serves the helper roles that the client starts by running its own executable.
func TestMain(m *testing.M) {
	if len(os.Args) >= 2 && os.Args[1] == sandbox.ProbeRole {
		os.Exit(sandbox.ProbeMain(os.Args[2:]))
	}
	if len(os.Args) == 2 && os.Args[1] == "agent-guard" {
		os.Exit(runner.GuardMain())
	}
	// The normal client's helper is its own program, so the test program also serves as a keeper.
	if len(os.Args) == 2 && os.Args[1] == runner.KeeperRole {
		os.Exit(runner.KeeperMain())
	}
	os.Exit(m.Run())
}
