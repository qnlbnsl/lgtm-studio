package agents

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"testing"
	"time"
)

// TestEndAgentsPassesTheCheckpointOfItsStop covers issue 1888. A runner with checkpoints stops
// while the agent supervisor inside a keeper still prepares the start: it waits for the start's
// instructions, which only a runner answers. end-agents then attaches and sends EndNow. The
// keeper's stop of a start that never spawned holds the checkpoint stop-latched, and the keeper
// relays it to the attached client. end-agents is that client, so it must answer the checkpoint, or
// the release waits for the latch and the keeper never ends.
func TestEndAgentsPassesTheCheckpointOfItsStop(t *testing.T) {
	t.Parallel()
	f := newKeeperFixture(t, acpAutoScript().turn(runnerGoal).wait("stay"))
	f.checkpoint = func(context.Context, string, string, string, uint64) error { return nil }
	r, cancel := f.open(t, "runner-run-one")
	defer cancel()

	// The start names instructions, and this runner has no caller for them, so the keeper's agent supervisor
	// keeps asking until its start limit of two minutes.
	command := runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)
	sum := sha256.Sum256([]byte("instructions of the start"))
	command.GetStartAgent().InstructionsSha256 = sum[:]
	execute, err := r.Admit(command, func() bool { return true })
	if err != nil || execute == nil {
		t.Fatal("the runner did not admit the start")
	}
	started, stopStart := context.WithCancel(f.ctx)
	defer stopStart()
	go func() { _, _ = execute(started) }()

	// The runner holds the keeper, so its stop leaves the start to the keeper, and the keeper's
	// agent supervisor prepares the start without a spawn.
	var record guardJournal
	if !guardFixtureWait(f.ctx, func() bool {
		r.mu.Lock()
		l := r.leads[runnerStart]
		attached := l != nil && l.keeper != nil
		r.mu.Unlock()
		var err error
		record, err = readGuardJournal(r.journalPath(runnerStart))
		if !attached || err != nil || !record.kept() || record.Phase != guardKept || !keeperAlive(record) {
			return false
		}
		inner, err := readGuardJournal(filepath.Join(record.KeeperDir, "runner", filepath.Base(r.journalPath(runnerStart))))
		return err == nil && inner.Phase == guardPendingLaunch
	}) {
		t.Fatal("the start has no keeper that prepares it")
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := r.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
	stopStart()
	if !keeperAlive(record) {
		t.Fatal("the keeper ended with its runner")
	}

	began := time.Now()
	if EndAgentsMain(f.root) != 0 {
		t.Fatalf("end-agents did not end the keeper of a start that waited for its instructions (after %s)", time.Since(began).Round(time.Second))
	}
	if keeperAlive(record) {
		t.Fatal("the keeper still runs after end-agents")
	}
}
