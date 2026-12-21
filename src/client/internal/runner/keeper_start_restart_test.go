package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A client that restarts while an agent is still starting leaves the start to its keeper. The next
// client gets the earlier process's StartAgent again, because its recovery attached that keeper,
// and answers it once the keeper's AgentStarted is numbered. Before the fix, the next client
// refused the StartAgent at once, and the server failed the agent with "start interrupted"
// (finding M1 of the conformance review of full survival).
func TestKeptStartInSetupIsAnsweredByItsKeeper(t *testing.T) {
	// Serial. Ending the kept agent stops its process group across a client restart.
	// The adapter holds its answer to session/new until the test writes "open", so the start
	// stays in its setup across the restart of the client.
	script := acpScript{}.initialize().expect("session/new", nil).mark("opening").wait("open").
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": acpFixtureConfig("default", "local", "medium")}).
		config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
		turn(runnerGoal).mark("first-read").wait("stay")
	f := newKeeperFixture(t, script)
	command := runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)

	first, cancelFirst := f.open(t, "client-run-one")
	execute, err := first.Admit(command, func() bool { return true })
	if err != nil {
		t.Fatalf("the first client did not admit the start: %v", err)
	}
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		_, _ = execute(f.ctx)
	}()
	f.marker(t, "opening")
	if !guardFixtureWait(f.ctx, func() bool {
		first.mu.Lock()
		defer first.mu.Unlock()
		l := first.leads[runnerStart]
		return l != nil && l.keeper != nil
	}) {
		t.Fatal("the first client did not attach the keeper that it started")
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the first client did not end: %v", err)
	}
	done()
	cancelFirst()
	<-firstDone
	if f.buffer.find(func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil }) != nil {
		t.Fatal("the start was numbered before the adapter opened its session")
	}

	second, cancelSecond := f.open(t, "client-run-two")
	defer cancelSecond()
	if kept, alive := second.KeptStart(runnerStart); !kept || !alive {
		t.Fatalf("the next client did not attach the keeper of the start in setup: kept %v, alive %v", kept, alive)
	}
	execute, err = second.Admit(command, func() bool { return true })
	if err != nil {
		t.Fatalf("the next client did not admit the earlier process's start: %v", err)
	}
	outcome := make(chan linkv1.CommandOutcome, 1)
	go func() {
		result, _ := execute(f.ctx)
		outcome <- result
	}()
	select {
	case got := <-outcome:
		t.Fatalf("the next client answered the start with %s before its keeper started the agent", got)
	case <-time.After(300 * time.Millisecond):
	}

	if err := os.WriteFile(filepath.Join(f.dir, "open"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	f.marker(t, "first-read")
	select {
	case got := <-outcome:
		if got != runnerDone {
			t.Fatalf("the next client answered the start with %s, want done", got)
		}
	case <-f.ctx.Done():
		t.Fatal("the next client did not answer the start")
	}
	started := f.buffer.find(func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil }).GetAgentStarted()
	if started.GetRunId() != "client-run-two" || started.GetStartId() != runnerStart {
		t.Fatalf("the start was numbered as %v", started)
	}
	if end := f.buffer.find(func(e *linkv1.Event) bool {
		return e.GetAgentEnded() != nil || e.GetAgentStartFailed() != nil
	}); end != nil {
		t.Fatalf("the agent ended: %v", end)
	}
	shutdown, done = context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := second.EndAgents(shutdown); err != nil {
		t.Fatalf("the second client did not end its agents: %v", err)
	}
}
