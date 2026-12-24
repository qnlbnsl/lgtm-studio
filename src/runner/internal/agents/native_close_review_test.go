package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
)

// The checks of the first review of item X4 of the interactive parity design: the decision to keep
// the checkout belongs to the change, and it is durable on the runner.

// TestStartOfAChangeKeepsTheCheckout checks that a start that belongs to a change of run mode keeps
// the worktree when it fails, and that its decision is on disk while it runs.
func TestStartOfAChangeKeepsTheCheckout(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	setup := func(t *testing.T) (*runnerFixture, string, string, string) {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		workspace := filepath.Join(root, "workspace")
		f := newRunnerFixture(t, build, 2, func(opts *Options) { opts.Workspace = workspace })
		lead := f.repo(t, "lead")
		exclude := filepath.Join(lead, ".git", "info", "exclude")
		if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil || os.WriteFile(exclude, []byte("started\nstay\n"), 0o600) != nil {
			t.Fatal("ignore the markers")
		}
		f.git(t, lead, "commit", "--quiet", "--allow-empty", "-m", "The lead's commit.")
		return f, workspace, lead, f.git(t, lead, "rev-parse", "HEAD")
	}
	command := func(lead, first string) *linkv1.Command {
		branch := "lgtm/builder-1-aaaaaa"
		cmd := runnerStartCommand("worker-1", "start-1", lead, &first)
		cmd.GetStartAgent().WorktreeBranch, cmd.GetStartAgent().KeepCheckout = &branch, true
		return cmd
	}

	t.Run("a failed start of a change keeps the worktree", func(t *testing.T) {
		t.Parallel()
		f, workspace, lead, first := setup(t)
		f.admit(t, command(lead, first), nil).require(t, runnerFail)
		row := f.failedStart(t, "worker-1", "start-1", runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING)
		if row.GetWorktreeRemoved() {
			t.Fatal("the failed start of a change reported its worktree as removed")
		}
		requireFolder(t, filepath.Join(workspace, worktreesFolder, "worker-1"), true)
	})

	t.Run("the decision is on disk while the start runs", func(t *testing.T) {
		t.Parallel()
		f, _, lead, first := setup(t)
		f.script(t, "start-1", acpAutoScript().turn(runnerGoal).mark("started").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.admit(t, command(lead, first), nil).require(t, runnerDone)
		if !f.runner.keepsCheckout("start-1") {
			t.Fatal("the runner admitted the start of a change without saving its decision")
		}
	})
}

// TestRecoveryKeepsTheCheckoutOfAChange checks that a runner that restarts after it took CLOSING
// keeps the worktree when it releases the start, and that the same release without the decision
// removes it.
func TestRecoveryKeepsTheCheckoutOfAChange(t *testing.T) {
	t.Parallel()
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Skip("the operating system did not report its boot identity")
	}
	for _, keep := range []bool{true, false} {
		w := newWorktreeFixture(t)
		worktree := w.worktreeOf(t, "worker-kept", "lgtm/builder-1-cccccc")
		root := claimTestRoot(t)
		buffer := &keeperBuffer{}
		r := survivalRunner(t, root, w.workspace, buffer)
		secret := make([]byte, keeperSecretBytes)
		socket := filepath.Join(os.TempDir(), keeperSocketPrefix+"gone", keeperSocketName)
		keptRecord(t, r, "worker-kept", "start-kept", worktree, boot, socket, secret, 3, true)
		if keep && r.saveKeepCheckout("start-kept") != nil {
			t.Fatal("save the earlier runner's decision")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		if err := r.Recover(ctx); err != nil {
			cancel()
			t.Fatalf("the runner did not recover: %v", err)
		}
		ended := buffer.wait(t, ctx, "the end of the kept agent", func(e *linkv1.Event) bool {
			return e.GetAgentEnded().GetStartId() == "start-kept"
		}).GetAgentEnded()
		cancel()
		if ended.GetWorktreeRemoved() == keep {
			t.Fatalf("with the decision %v, the release reported the worktree removed: %v", keep, ended.GetWorktreeRemoved())
		}
		requireFolder(t, worktree, keep)
	}
}

// TestKeeperSavesTheDecisionBeforeTheClose checks the second review's finding 2: the keeper's
// agent supervisor saves the decision to keep the checkout in the runner's marker of the start, before it
// reports CLOSING, so a runner that dies before it takes the report still keeps the checkout. The
// keeper's own release does not remove that marker.
func TestKeeperSavesTheDecisionBeforeTheClose(t *testing.T) {
	t.Parallel()
	marker := filepath.Join(t.TempDir(), "runner-marker.keep")
	f, _ := newNativeCloseFixture(t, func(o *Options) { o.keepMarker = marker })
	f.admit(t, &linkv1.Command{Id: "cancel-1", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 1,
	}}}, nil).require(t, runnerDone)
	f.admit(t, closeWhenIdle("close-1"), nil).require(t, runnerDone)
	row := waitRow(t, f, "AgentIdleClose", func(e *linkv1.Event) bool { return e.GetAgentIdleClose() != nil }).GetAgentIdleClose()
	if row.GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING {
		t.Fatalf("the keeper reported %v", row.GetOutcome())
	}
	waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the keeper's runner did not leave the decision in the runner's marker")
	}
	if keepMarkerFor(f.runner.journalPath(runnerStart)) != f.runner.keepPath(runnerStart) {
		t.Fatal("the keeper names a marker that the runner's release does not read")
	}
}

// TestCloseWhenIdleWithoutTheDecisionClosesNothing checks that a keeper that cannot save the
// decision, as on a full disk, closes nothing: it reports NOT_IDLE with the cause, and a page's keys
// reach the program again.
func TestCloseWhenIdleWithoutTheDecisionClosesNothing(t *testing.T) {
	t.Parallel()
	marker := filepath.Join(t.TempDir(), "missing", "runner-marker.keep")
	f, _ := newNativeCloseFixture(t, func(o *Options) { o.keepMarker = marker })
	f.admit(t, &linkv1.Command{Id: "cancel-1", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 1,
	}}}, nil).require(t, runnerDone)
	f.admit(t, closeWhenIdle("close-1"), nil).require(t, runnerDone)
	row := waitRow(t, f, "AgentIdleClose", func(e *linkv1.Event) bool { return e.GetAgentIdleClose() != nil }).GetAgentIdleClose()
	if row.GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE || row.GetCause() != causeKeepUnsaved {
		t.Fatalf("the keeper reported %v with the cause %q", row.GetOutcome(), row.GetCause())
	}
	l, _ := f.runner.natives.Load(runnerStart)
	f.runner.mu.Lock()
	s := l.(*lead).native
	closing := s.closing || s.stopping
	f.runner.mu.Unlock()
	if closing || s.host.InputRefused() {
		t.Fatal("the keeper kept the program reserved or refused keys after it closed nothing")
	}
	for _, row := range f.reports.snapshot() {
		if row.GetAgentEnded() != nil {
			t.Fatal("the program was closed without the decision on disk")
		}
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
}

// TestCloseWhenIdleLeavesATurnWhoseHookCameLate checks the second review's finding 3: a page's
// Enter whose prompt hook reaches the keeper only after the settle time, when the keeper already
// reported CLOSING, starts a turn that the keeper leaves alone. It reports NOT_IDLE, takes keys
// again and does not stop the program.
func TestCloseWhenIdleLeavesATurnWhoseHookCameLate(t *testing.T) {
	// Serial. This case changes the shared nativeCloseLimit setting.
	limit, settle := nativeCloseLimit, nativeInputSettle
	nativeCloseLimit, nativeInputSettle = 5*time.Second, 300*time.Millisecond
	t.Cleanup(func() { nativeCloseLimit, nativeInputSettle = limit, settle })
	f, _ := newNativeCloseFixture(t)
	f.admit(t, &linkv1.Command{Id: "cancel-1", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 1,
	}}}, nil).require(t, runnerDone)
	waitRow(t, f, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))
	l, _ := f.runner.natives.Load(runnerStart)
	f.runner.mu.Lock()
	s := l.(*lead).native
	f.runner.mu.Unlock()
	manager := terminal.NewManager(terminal.Options{StateDir: f.root})
	attachment, err := manager.Attach(f.ctx, interactiveRequest().GetTerminalId(), 0)
	if err != nil {
		t.Fatalf("the agent's terminal is not attachable: %v", err)
	}
	defer attachment.Close()
	// The stand-in holds the prompt hook of a SLOW prompt back for 1.5 seconds.
	if err := attachment.Write([]byte("WAIT SLOW\r")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.host.LastInput().IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("the page's keys did not reach the program")
		}
		time.Sleep(time.Millisecond)
	}
	f.admit(t, closeWhenIdle("close-1"), nil).require(t, runnerDone)
	var outcomes []linkv1.IdleCloseOutcome
	for _, row := range f.reports.snapshot() {
		if c := row.GetAgentIdleClose(); c != nil {
			outcomes = append(outcomes, c.GetOutcome())
		}
		if row.GetAgentEnded() != nil {
			t.Fatal("the keeper stopped the program over the turn whose hook came late")
		}
	}
	if len(outcomes) != 2 || outcomes[0] != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING ||
		outcomes[1] != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE {
		t.Fatalf("the keeper reported %v, want CLOSING held through the settle time and then NOT_IDLE", outcomes)
	}
	f.runner.mu.Lock()
	closing := s.closing || s.stopping
	f.runner.mu.Unlock()
	if closing || s.host.InputRefused() {
		t.Fatal("the keeper kept the program reserved or refused keys after the turn began")
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
}

// TestKeptStopOfAChangeIsDurable checks that the runner saves the decision of a stop that keeps the
// checkout before it hands the stop to the keeper.
func TestKeptStopOfAChangeIsDurable(t *testing.T) {
	t.Parallel()
	r, link := keptRunner(t, "agent-stop", "start-stop")
	r.dir = t.TempDir()
	if _, kept := r.admitKept(&linkv1.Command{Id: "stop-1", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: "agent-stop", StartId: "start-stop", KeepCheckout: true,
	}}}, nil); !kept {
		t.Fatal("the runner did not hand the stop to the keeper")
	}
	if !r.keepsCheckout("start-stop") {
		t.Fatal("the runner admitted a stop that keeps the checkout without saving its decision")
	}
	if len(pushedCommands(link)) != 1 {
		t.Fatal("the stop did not reach the keeper")
	}
}

// TestCloseWhenIdleWaitsForAPageKey checks issue 1911 on the runner: a page's Enter that reached
// the program just before the keeper refused keys starts a turn, and the keeper does not take the
// program for idle by the state it had before the turn's hook was read. The turn runs on, and the
// keeper reports NOT_IDLE.
func TestCloseWhenIdleWaitsForAPageKey(t *testing.T) {
	// Serial. This case changes the shared nativeCloseLimit setting.
	limit, settle := nativeCloseLimit, nativeInputSettle
	nativeCloseLimit, nativeInputSettle = 1500*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { nativeCloseLimit, nativeInputSettle = limit, settle })
	f, _ := newNativeCloseFixture(t)
	f.admit(t, &linkv1.Command{Id: "cancel-1", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 1,
	}}}, nil).require(t, runnerDone)
	waitRow(t, f, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))
	l, _ := f.runner.natives.Load(runnerStart)
	f.runner.mu.Lock()
	s := l.(*lead).native
	f.runner.mu.Unlock()

	manager := terminal.NewManager(terminal.Options{StateDir: f.root})
	attachment, err := manager.Attach(f.ctx, interactiveRequest().GetTerminalId(), 0)
	if err != nil {
		t.Fatalf("the agent's terminal is not attachable: %v", err)
	}
	defer attachment.Close()
	if err := attachment.Write([]byte("WAIT on the page\r")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.host.LastInput().IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("the page's keys did not reach the program")
		}
		time.Sleep(time.Millisecond)
	}
	f.admit(t, closeWhenIdle("close-1"), nil).require(t, runnerDone)
	row := waitRow(t, f, "AgentIdleClose", func(e *linkv1.Event) bool { return e.GetAgentIdleClose() != nil }).GetAgentIdleClose()
	if row.GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE {
		t.Fatalf("the keeper reported %v while the page's turn ran", row.GetOutcome())
	}
	for _, row := range f.reports.snapshot() {
		if row.GetAgentEnded() != nil {
			t.Fatal("the keeper closed the program over the page's turn")
		}
	}
	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
}

// TestChangeToACPDiscardsTheOwnersDraft checks the decision of 2026-12-04 on a change to the ACP
// mode while the owner's unsent text is in the program's input box: the change does not wait for an
// empty box, the keeper reports CLOSING, erases the text, closes the program with /exit, and the
// start's worktree and its ignored files stay.
func TestChangeToACPDiscardsTheOwnersDraft(t *testing.T) {
	// Serial. This case changes the shared nativeCloseLimit setting.
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	limit, settle := nativeCloseLimit, nativeInputSettle
	nativeCloseLimit, nativeInputSettle = 10*time.Second, 300*time.Millisecond
	t.Cleanup(func() { nativeCloseLimit, nativeInputSettle = limit, settle })
	build := buildACPFixture(t)
	native := nativeFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(root, "workspace")
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Workspace = workspace
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
	})
	repo := f.repo(t, "lead")
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil || os.WriteFile(exclude, []byte("cache\n"), 0o600) != nil {
		t.Fatal("ignore the cache")
	}
	f.git(t, repo, "commit", "--quiet", "--allow-empty", "-m", "The lead's commit.")
	first, branch := f.git(t, repo, "rev-parse", "HEAD"), "lgtm/builder-1-aaaaaa"
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, repo, "Say hello"
	request.FirstCommit, request.WorktreeBranch = &first, &branch
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	waitRow(t, f, "the goal's TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil })
	waitRow(t, f, "IDLE", terminalState(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE))
	path := filepath.Join(workspace, worktreesFolder, runnerAgent)
	if os.WriteFile(filepath.Join(path, "cache"), []byte("kept"), 0o600) != nil {
		t.Fatal("write an ignored file into the worktree")
	}

	l, _ := f.runner.natives.Load(runnerStart)
	f.runner.mu.Lock()
	s := l.(*lead).native
	f.runner.mu.Unlock()
	manager := terminal.NewManager(terminal.Options{StateDir: f.root})
	attachment, err := manager.Attach(f.ctx, request.GetTerminalId(), 0)
	if err != nil {
		t.Fatalf("the agent's terminal is not attachable: %v", err)
	}
	defer attachment.Close()
	if err := attachment.Write([]byte("owner draft")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.host.EmptyInput() || s.host.LastInput().IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("the program did not draw the owner's draft")
		}
		time.Sleep(10 * time.Millisecond)
	}

	f.admit(t, closeWhenIdle("close-1"), nil).require(t, runnerDone)
	row := waitRow(t, f, "AgentIdleClose", func(e *linkv1.Event) bool { return e.GetAgentIdleClose() != nil }).GetAgentIdleClose()
	if row.GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING {
		t.Fatalf("the keeper reported %v with the owner's draft in the box", row.GetOutcome())
	}
	ended := waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil }).GetAgentEnded()
	if ended.GetReason() != runnerStop || ended.GetWorktreeRemoved() {
		t.Fatalf("the program ended with %v, worktree removed %v", ended.GetReason(), ended.GetWorktreeRemoved())
	}
	if data, err := os.ReadFile(filepath.Join(path, "cache")); err != nil || string(data) != "kept" {
		t.Fatal("the change lost the worktree's ignored file")
	}
	home, err := agentHarnessHome(f.root, runnerAgent)
	if err != nil {
		t.Fatal(err)
	}
	hooks, err := os.ReadFile(filepath.Join(home, "fake-hooks.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(hooks), "owner draft") || !strings.Contains(string(hooks), "prompt_input_exit") {
		t.Fatalf("the program did not close by /exit in an empty box: %s", hooks)
	}
}
