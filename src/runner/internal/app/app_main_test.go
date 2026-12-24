package app

import (
	"os"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// TestMain serves the helper roles that the runner starts by running its own executable.
func TestMain(m *testing.M) {
	if len(os.Args) >= 2 && os.Args[1] == sandbox.ProbeRole {
		os.Exit(sandbox.ProbeMain(os.Args[2:]))
	}
	if len(os.Args) == 2 && os.Args[1] == "agent-guard" {
		os.Exit(agents.GuardMain())
	}
	// The normal runner's helper is its own program, so the test program also serves as a keeper.
	if len(os.Args) == 2 && os.Args[1] == agents.KeeperRole {
		os.Exit(agents.KeeperMain())
	}
	os.Exit(m.Run())
}
