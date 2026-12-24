package agents

import (
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestSteerTextAllowsServerLine checks the second review round of issue 194. A Steer may carry the
// server's line of a possible repeat on top of a message of full size, as one input, and no more.
func TestSteerTextAllowsServerLine(t *testing.T) {
	t.Parallel()
	r := &Runner{}
	steer := func(size int) error {
		_, err := r.admitSteer(&linkv1.Steer{AgentId: "agent-1", StartId: "start-1", Turn: 1, Item: 2,
			Text: strings.Repeat("a", size)}, nil)
		return err
	}
	if err := steer(32768 + 128); errors.Is(err, errRunnerCommand) {
		t.Error("A message of full size with the line of a possible repeat was refused.")
	}
	if err := steer(32768 + 129); !errors.Is(err, errRunnerCommand) {
		t.Error("A message above the allowance of the server's line was accepted.")
	}
}
