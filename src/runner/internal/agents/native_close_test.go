package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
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

// The stop of a finished agent is not the owner's. While the terminal has unsent text, an open dialog or a
// turn, the keeper refuses it with that reason, and nothing changes for the owner: the text stays, and the
// program takes keys. Once the terminal is empty, the same stop ends the agent.
func TestStopOfAFinishedAgentWaitsForTheTerminal(t *testing.T) {
	// Serial. This case changes the shared nativeInputSettle setting.
	settle := nativeInputSettle
	nativeInputSettle = 300 * time.Millisecond
	t.Cleanup(func() { nativeInputSettle = settle })
	f, _ := newNativeCloseFixture(t)
	l, _ := f.runner.natives.Load(runnerStart)
	f.runner.mu.Lock()
	s := l.(*lead).native
	f.runner.mu.Unlock()
	refusals := 0
	stop := func(want linkv1.CommandOutcome) {
		t.Helper()
		f.admit(t, &linkv1.Command{Id: fmt.Sprintf("finished-%d", f.commands.Add(1)), Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
			AgentId: runnerAgent, StartId: runnerStart, KeepCheckout: true, MayRefuse: true}}}, nil).require(t, want)
	}
	refused := func(holds string) {
		t.Helper()
		stop(runnerFail)
		refusals++
		var rows []*linkv1.AgentIdleClose
		for _, row := range f.reports.snapshot() {
			if row.GetAgentEnded() != nil {
				t.Fatal("The refused stop ended the agent.")
			}
			if row := row.GetAgentIdleClose(); row != nil {
				rows = append(rows, row)
			}
		}
		if len(rows) != refusals || rows[refusals-1].GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE || rows[refusals-1].GetCause() != holds {
			t.Fatalf("The keeper reported %v, want %d refusals and the last one with %q.", rows, refusals, holds)
		}
		if s.host.InputRefused() || f.runner.keepsCheckout(runnerStart) {
			t.Fatal("The refused stop left the terminal closed to keys, or a decision about the checkout.")
		}
	}
	screenIs := func(what string, ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ready(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("The program did not show %s.", what)
			}
		}
	}
	refused("It has a turn in its terminal.")
	f.admit(t, &linkv1.Command{Id: "cancel-1", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{AgentId: runnerAgent, StartId: runnerStart, Turn: 1}}}, nil).require(t, runnerDone)
	waitRow(t, f, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))

	attachment, err := terminal.NewManager(terminal.Options{StateDir: f.root}).Attach(f.ctx, interactiveRequest().GetTerminalId(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Close()
	keys := func(text string) {
		t.Helper()
		if err := attachment.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	keys("DIALOG")
	screenIs("the dialog", func() bool { return s.host.Screen().State == screen.Waiting })
	refused("Its terminal shows an open dialog.")
	keys("\r")
	screenIs("its empty input", func() bool { return s.host.Screen().State == screen.Idle && s.host.EmptyInput() })

	keys("owner draft")
	screenIs("the draft", func() bool { return !s.host.EmptyInput() })
	time.Sleep(2 * nativeInputSettle)
	for range 3 {
		refused("Its terminal has unsent text.")
	}
	keys(" goes on\r")
	waitRow(t, f, "the turn of the whole draft", func(e *linkv1.Event) bool {
		return strings.Contains(e.String(), "owner draft goes on")
	})
	screenIs("its empty input", func() bool { return s.host.Screen().State == screen.Idle && s.host.EmptyInput() })
	screenIs("the end of the turn", func() bool {
		f.runner.mu.Lock()
		defer f.runner.mu.Unlock()
		return s.idleLocked()
	})
	time.Sleep(2 * nativeInputSettle)
	stop(runnerDone)
	if ended := waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded(); ended.GetReason() != runnerStop {
		t.Fatalf("The agent ended with %v.", ended.GetReason())
	}
}

// A stop of the owner, or one for an authority that ended, ends the agent although its terminal has unsent text.
func TestStopThatMayNotBeRefusedEndsTheAgentOverUnsentText(t *testing.T) {
	t.Parallel()
	f, _ := newNativeCloseFixture(t)
	l, _ := f.runner.natives.Load(runnerStart)
	f.runner.mu.Lock()
	s := l.(*lead).native
	f.runner.mu.Unlock()
	attachment, err := terminal.NewManager(terminal.Options{StateDir: f.root}).Attach(f.ctx, interactiveRequest().GetTerminalId(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Close()
	if err := attachment.Write([]byte("owner draft")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); s.host.EmptyInput(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("The program did not show the draft.")
		}
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
	if ended := waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded(); ended.GetReason() != runnerStop {
		t.Fatalf("The agent ended with %v.", ended.GetReason())
	}
}

// The runner hands the stop of a finished agent to the keeper and decides nothing before the keeper took it.
// A keeper of an earlier build would end the agent over the owner's text, so it does not get such a stop.
func TestRefusableStopDecidesNothingBeforeTheKeeper(t *testing.T) {
	t.Parallel()
	for name, older := range map[string]bool{"this build": false, "an earlier build": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, link := keptRunner(t, "agent-stop", "start-stop")
			r.dir, link.older = t.TempDir(), older
			run, kept := r.admitKept(&linkv1.Command{Id: "stop-1", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
				AgentId: "agent-stop", StartId: "start-stop", KeepCheckout: true, MayRefuse: true}}}, nil)
			if !kept || r.keepsCheckout("start-stop") || r.leads["start-stop"].endReason != 0 {
				t.Fatal("The runner took the end of the agent for certain.")
			}
			if sent := len(pushedCommands(link)); older && sent != 0 || !older && sent != 1 {
				t.Fatalf("The keeper got %d commands.", sent)
			}
			if older {
				if outcome, err := run(t.Context()); outcome != actionFailed || err != nil {
					t.Fatalf("The stop was answered with %v, %v.", outcome, err)
				}
			}
		})
	}
}
