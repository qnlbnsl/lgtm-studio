package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestStopOfAChangeKeepsTheCheckout checks rule 5 of the interactive parity design: the stop of a
// change of run mode keeps a clean worktree as it is, its ignored files included, where an ordinary
// stop removes it.
func TestStopOfAChangeKeepsTheCheckout(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(root, "workspace")
	f := newRunnerFixture(t, build, 2, func(opts *Options) { opts.Workspace = workspace })
	lead := f.repo(t, "lead")
	exclude := filepath.Join(lead, ".git", "info", "exclude")
	if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil || os.WriteFile(exclude, []byte("started\nstay\ncache\n"), 0o600) != nil {
		t.Fatal("ignore the markers and the cache")
	}
	f.git(t, lead, "commit", "--quiet", "--allow-empty", "-m", "The lead's commit.")
	first, branch := f.git(t, lead, "rev-parse", "HEAD"), "lgtm/builder-1-aaaaaa"
	f.script(t, "start-1", acpAutoScript().turn(runnerGoal).mark("started").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
	cmd := runnerStartCommand("worker-1", "start-1", lead, &first)
	cmd.GetStartAgent().WorktreeBranch = &branch
	f.admit(t, cmd, nil).require(t, runnerDone)
	path := filepath.Join(workspace, worktreesFolder, "worker-1")
	f.marker(t, path, "started")
	if os.WriteFile(filepath.Join(path, "cache"), []byte("kept"), 0o600) != nil {
		t.Fatal("write an ignored file")
	}

	f.admit(t, &linkv1.Command{Id: "stop-change", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: "worker-1", StartId: "start-1", KeepCheckout: true,
	}}}, nil).require(t, runnerDone)
	if f.ended(t, "worker-1", "start-1", runnerRun, runnerStop).GetWorktreeRemoved() {
		t.Fatal("the stop of a change reported its worktree as removed")
	}
	if data, err := os.ReadFile(filepath.Join(path, "cache")); err != nil || string(data) != "kept" {
		t.Fatal("the stop of a change lost the worktree's ignored file")
	}

	// A later stop of the same start that does not keep the checkout gives it back.
	f.admit(t, &linkv1.Command{Id: "stop-later", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: "worker-1", StartId: "start-1",
	}}}, nil).require(t, runnerDone)
	if !f.ended(t, "worker-1", "start-1", runnerRun, runnerStop).GetWorktreeRemoved() {
		t.Fatal("the later stop did not give the worktree back")
	}
	requireFolder(t, path, false)
}

// TestCloseWhenIdleWaitsForTheIdleProgram checks rule 4 on the runner: CloseWhenIdle refuses a
// page's keys at once, waits while a turn runs, and at the program's idle moment reports CLOSING
// and then ends the start as stopped.
func TestCloseWhenIdleWaitsForTheIdleProgram(t *testing.T) {
	t.Parallel()
	f, started := newNativeCloseFixture(t)
	closing := f.admit(t, closeWhenIdle("close-1"), nil)
	refused := func() bool {
		l, ok := f.runner.natives.Load(runnerStart)
		if !ok {
			return false
		}
		f.runner.mu.Lock()
		s := l.(*lead).native
		f.runner.mu.Unlock()
		return s != nil && s.host.InputRefused()
	}
	if !refused() {
		t.Fatal("CloseWhenIdle did not refuse a page's keys at once")
	}
	select {
	case <-closing.done:
		t.Fatal("CloseWhenIdle closed a program whose turn runs")
	case <-time.After(300 * time.Millisecond):
	}
	for _, row := range f.reports.snapshot() {
		if row.GetAgentIdleClose() != nil || row.GetAgentEnded() != nil {
			t.Fatalf("the keeper reported %v before the program was idle", row)
		}
	}
	f.admit(t, &linkv1.Command{Id: "cancel-1", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 1,
	}}}, nil).require(t, runnerDone)
	closing.require(t, runnerDone)
	ended := waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded()
	if ended.GetReason() != runnerStop {
		t.Fatalf("the closed program ended with %v, want stopped", ended.GetReason())
	}
	closeAt, endAt := -1, -1
	for i, row := range f.reports.snapshot() {
		if c := row.GetAgentIdleClose(); c != nil {
			closeAt = i
			if c.GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING || c.GetWriterFence() != 3 ||
				c.GetStartId() != runnerStart || c.GetRunId() != started.GetRunId() {
				t.Fatalf("the keeper reported %v", c)
			}
		}
		if row.GetAgentEnded() != nil {
			endAt = i
		}
	}
	if closeAt < 0 || endAt < closeAt {
		t.Fatalf("CLOSING came at %d and the end at %d", closeAt, endAt)
	}
}

// TestCloseWhenIdleKeepsABusyProgram checks rule 6 on the runner: a program that is not idle within
// the limit keeps running, the keeper reports NOT_IDLE, and a page's keys reach it again.
func TestCloseWhenIdleKeepsABusyProgram(t *testing.T) {
	// Serial. This case changes the shared nativeCloseLimit setting.
	limit := nativeCloseLimit
	nativeCloseLimit = 300 * time.Millisecond
	t.Cleanup(func() { nativeCloseLimit = limit })
	f, _ := newNativeCloseFixture(t)
	f.admit(t, closeWhenIdle("close-1"), nil).require(t, runnerDone)
	row := waitRow(t, f, "AgentIdleClose", func(e *linkv1.Event) bool { return e.GetAgentIdleClose() != nil }).GetAgentIdleClose()
	if row.GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE {
		t.Fatalf("the keeper reported %v for a busy program", row.GetOutcome())
	}
	l, _ := f.runner.natives.Load(runnerStart)
	f.runner.mu.Lock()
	s := l.(*lead).native
	f.runner.mu.Unlock()
	if s == nil || s.host.InputRefused() {
		t.Fatal("a page's keys stay refused after NOT_IDLE")
	}
	for _, row := range f.reports.snapshot() {
		if row.GetAgentEnded() != nil {
			t.Fatal("the busy program was closed")
		}
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
}

// TestCloseWhenIdleFailsOnAnACPStart checks that CloseWhenIdle answers failed for a start that is
// not interactive and leaves it running.
func TestCloseWhenIdleFailsOnAnACPStart(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	f := newRunnerFixture(t, build, 2, func(*Options) {})
	dir := f.repo(t, "lead")
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("started").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
	f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
	f.marker(t, dir, "started")
	f.admit(t, closeWhenIdle("close-1"), nil).require(t, runnerFail)
	for _, row := range f.reports.snapshot() {
		if row.GetAgentEnded() != nil || row.GetAgentIdleClose() != nil {
			t.Fatalf("CloseWhenIdle changed an ACP start: %v", row)
		}
	}
}

func closeWhenIdle(id string) *linkv1.Command {
	return &linkv1.Command{Id: id, Action: &linkv1.Command_CloseWhenIdle{CloseWhenIdle: &linkv1.CloseWhenIdle{
		AgentId: runnerAgent, StartId: runnerStart,
	}}}
}

// newNativeCloseFixture starts the stand-in program on a turn that runs until it is cancelled.
func newNativeCloseFixture(t *testing.T, options ...func(*Options)) (*runnerFixture, *linkv1.AgentStarted) {
	t.Helper()
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.toolsSocket = shortRunnerSocket(t)
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
		for _, option := range options {
			option(o)
		}
	})
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, f.repo(t, "lead"), "WAIT here"
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	started := waitRow(t, f, "AgentStarted", func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil }).GetAgentStarted()
	waitRow(t, f, "WORKING", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING))
	return f, started
}

// TestLaterStopKeepsTheCheckout sends an ordinary stop, and one that keeps the checkout while the
// first one still ends the start. The checkout stays, because its removal has not begun.
func TestLaterStopKeepsTheCheckout(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, keep := range []bool{false, true} {
		workspace := filepath.Join(claimTestRoot(t), "workspace")
		f := newRunnerFixture(t, build, 2, func(opts *Options) { opts.Workspace = workspace })
		lead := f.repo(t, "lead")
		f.git(t, lead, "commit", "--quiet", "--allow-empty", "-m", "The lead's commit.")
		first, branch := f.git(t, lead, "rev-parse", "HEAD"), "lgtm/builder-1-aaaaaa"
		f.script(t, "start-1", acpAutoScript().turn(runnerGoal).wait("stay"), false)
		before, latch := f.gate("before-guard-spawn", "worker-1", "start-1", 0), f.gate("stop-latched", "worker-1", "start-1", 0)
		cmd := runnerStartCommand("worker-1", "start-1", lead, &first)
		cmd.GetStartAgent().WorktreeBranch = &branch
		start := f.admit(t, cmd, nil)
		f.waitGate(t, before)
		stop := f.stop(t, "worker-1", "start-1")
		f.waitGate(t, latch)
		if keep {
			f.admit(t, &linkv1.Command{Id: "stop-2", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
				AgentId: "worker-1", StartId: "start-1", KeepCheckout: true,
			}}}, nil)
			for !f.runner.keepsCheckout("start-1") {
				time.Sleep(time.Millisecond)
			}
		}
		latch.open()
		before.open()
		start.require(t, runnerFail)
		stop.require(t, runnerDone)
		if f.ended(t, "worker-1", "start-1", runnerRun, runnerStop).GetWorktreeRemoved() == keep {
			t.Fatalf("With a later stop that keeps the checkout %t, the worktree was removed: %t.", keep, !keep)
		}
		requireFolder(t, filepath.Join(workspace, worktreesFolder, "worker-1"), keep)
	}
}

// TestStopOfAStartIsAnEnd reports a start that failed under a stop as ended. The report of a failed
// start has no reason for a stop, and the link refuses it and stops the whole runner.
func TestStopOfAStartIsAnEnd(t *testing.T) {
	t.Parallel()
	f := newRunnerFixture(t, buildACPFixture(t), 2)
	r := f.runner
	r.mu.Lock()
	l := newLead(runnerAgent, runnerStart, runnerRun)
	r.leads[l.id] = l
	l.endReason = reasonStopped
	job := r.startReleaseLocked(l, releaseEvidence{Reason: reasonStopped, BeforeStart: true})
	r.mu.Unlock()
	if err := waitRelease(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if job.event.GetAgentEnded().GetReason() != reasonStopped {
		t.Fatalf("The stopped start was reported as %v.", job.event)
	}
}
