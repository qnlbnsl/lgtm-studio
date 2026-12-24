package link

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The link asks the agent supervisor whether the keeper of a start is attached before it takes the filter's
// lock. The agent supervisor's lock comes before the filter's: the agent supervisor holds its lock while it commits its
// inventory and a release, and the commit takes the filter's lock. A Steer that the server sent again
// after a restart of the runner, while the runner numbered its first inventory, otherwise stopped
// both, and the keeper's reader, the next commands and the runner's stop waited for ever
// (issue 1872).
func TestKeptCommandAsksTheRunnerOutsideTheFilterLock(t *testing.T) {
	t.Parallel()
	steer := scanCommand(51, 2, tNow.Add(2*time.Minute))
	start := sprint5ID(52)
	steer.Action = &linkv1.Command_Steer{Steer: &linkv1.Steer{
		AgentId: sprint5ID(50), StartId: start, Turn: 1, Item: 1, Text: "Steered text.",
	}}
	s := keptCommandAfterRestart(t, steer, start)

	f := newCommandFixture(t, s, nil, nil, nil)
	f.handler.filter = NewOutgoingFilter()
	f.handler.state = &linkv1.MachineState{Revision: 1, Approval: linkv1.Approval_APPROVAL_APPROVED}
	asked := 0
	s.setKeptStarts(func(kept string) bool {
		asked++
		if !f.handler.filter.mu.TryLock() {
			t.Error("The link asked the runner about a kept start while it held the filter's lock.")
		} else {
			f.handler.filter.mu.Unlock()
		}
		return kept == start
	})
	admitted := make(chan struct{}, 1)
	f.handler.setRunnerCommands(runnerCommandOptions{
		admit: func(*linkv1.Command, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			admitted <- struct{}{}
			return func(context.Context) (linkv1.CommandOutcome, error) { return commandDone, nil }, nil
		},
	})
	requireContinues(t, f, steer)
	if asked == 0 {
		t.Fatal("The link never asked the runner whether the start is kept.")
	}
	select {
	case <-admitted:
	default:
		t.Fatal("The Steer of the kept start was not handed to the runner again.")
	}
	if completion := <-f.handler.runnerCompletions(); completion.id != steer.GetId() || completion.outcome != commandDone {
		t.Fatalf("The runner's outcome was %v for %q.", completion.outcome, completion.id)
	}
}
