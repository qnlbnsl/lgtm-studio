package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A runner with checkpoints observes and holds a step of the agent supervisor inside a keeper, as it held
// the step of its own agent supervisor before the keeper. Issue 1865: the keeper gave its agent supervisor no
// checkpoint, so a held before-prompt-write never reached the test and the prompt went out at once.
func TestKeeperRelaysCheckpointToRunner(t *testing.T) {
	t.Parallel()
	f := newKeeperFixture(t, acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay"))
	type reached struct {
		agent, start string
		number       uint64
	}
	held, release := make(chan reached, 4), make(chan struct{})
	f.checkpoint = func(ctx context.Context, name, agent, start string, number uint64) error {
		if name != "before-prompt-write" {
			return nil
		}
		held <- reached{agent, start, number}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r, cancel := f.open(t, "runner-run-one")
	defer cancel()
	done := make(chan linkv1.CommandOutcome, 1)
	go func() { done <- run(t, f.ctx, r, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)) }()

	var got reached
	select {
	case got = <-held:
	case <-time.After(30 * time.Second):
		t.Fatal("the runner did not see before-prompt-write of the runner inside the keeper")
	}
	if got.agent != runnerAgent || got.start != runnerStart || got.number != 1 {
		t.Fatalf("the checkpoint named agent %q, start %q and turn %d", got.agent, got.start, got.number)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(f.dir, "first-read")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the prompt reached the agent while the runner held the checkpoint")
	}
	close(release)
	f.marker(t, "first-read")
	select {
	case outcome := <-done:
		if outcome != runnerDone {
			t.Fatalf("the start ended with %s", outcome)
		}
	case <-f.ctx.Done():
		t.Fatal("the start did not settle")
	}
	stop := &linkv1.Command{Id: "stop", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
	}}
	if outcome := run(t, f.ctx, r, stop); outcome != runnerDone {
		t.Fatalf("the stop ended with %s", outcome)
	}
	shutdown, finished := context.WithTimeout(f.ctx, 10*time.Second)
	defer finished()
	if err := r.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
}
