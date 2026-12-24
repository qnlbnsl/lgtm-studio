package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of item s1-surv-C3: a restart of the machine, the resume of a session without a turn,
// and an update of the runner program.

const (
	survivalMachineRestarted = linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED
	survivalRunnerUpdated    = linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED
)

// A resume with a session and no goal resumes the session and writes no message. The agent's next
// message is answered in the same session.
func TestSurvivalResumeWithoutTurn(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	f := newRunnerFixture(t, build, 1)
	dir := f.repo(t, "lead")
	f.scriptReported(t, runnerStart, acpResumeScript(acpFields{
		"loadSession": true, "sessionCapabilities": acpFields{"resume": acpFields{}},
	}).expect(acpResumeMethod, nil).reply(acpFields{"configOptions": acpFixtureConfig("default", "local", "medium")}).
		config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
		turn(runnerNext).startReport(acpFixtureSession, runnerCleanReport(dir)).
		frame(runnerText("Answer in the same session.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay"))

	cmd := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	session := acpFixtureSession
	start := cmd.GetStartAgent()
	start.Goal, start.ResumeSessionId, start.OpeningTurn = "", &session, 0
	f.admit(t, cmd, nil).require(t, runnerDone)
	for _, row := range f.reports.snapshot() {
		if row.GetTurnEnded() != nil || row.GetThreadOutput() != nil || row.GetMessageDelivered() != nil {
			t.Fatal("a resume without a turn reported a turn")
		}
	}
	if started := f.reports.first(t).GetAgentStarted(); started.GetSessionId() != acpFixtureSession {
		t.Fatal("the resume without a turn did not report the saved session first")
	}

	f.prompt(t, runnerStart, 1, runnerNext).require(t, runnerDone)
	f.turnEnded(t, runnerStart, 1, runnerFinished)
	if text := runnerTurnText(f.reports.snapshot(), 1); text != "Answer in the same session." {
		t.Fatalf("the next message was answered with %q", text)
	}
}

// survivalRunner opens a runner's agent supervisor with keepers on a state folder, without recovering.
func survivalRunner(t *testing.T, root, workspace string, buffer *keeperBuffer) *Runner {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r, err := New(ctx, Options{
		StateDir: root, Limit: 4, RunID: "runner-run-after", Keepers: true, Workspace: workspace,
		Emit: buffer.emit,
	})
	if err != nil {
		t.Fatal("the runner's runner did not open")
	}
	buffer.runner = r
	t.Cleanup(func() {
		shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = r.Shutdown(shutdown)
	})
	return r
}

// keptRecord writes the journal of a start whose keeper wrote its record, as a keeper of an
// earlier runner process leaves it. taken is the keeper's sequence that the earlier runner took.
func keptRecord(t *testing.T, r *Runner, agent, start, checkout, boot, socket string, secret []byte, taken uint64, worktree bool) guardJournal {
	t.Helper()
	var stat unix.Stat_t
	if unix.Stat(checkout, &stat) != nil {
		t.Fatal("read the start's folder")
	}
	record := guardJournal{
		AgentID: agent, StartID: start, RunID: "runner-run-before", Phase: guardKept,
		CheckoutPath: checkout, Device: uint64(stat.Dev), Inode: stat.Ino,
		// The process number of the test itself, with a start time that never matches it, so no
		// recovery can take this process for the keeper.
		KeeperPID: os.Getpid(), KeeperStartTime: 1, KeeperBoot: boot,
		KeeperSecret: hex.EncodeToString(secret), KeeperDir: r.keeperDir(start), KeeperSocket: socket,
		Worktree: worktree,
	}
	if writeGuardJournal(r.journalPath(start), record) != nil {
		t.Fatal("write the kept record")
	}
	if taken > 0 && r.writeTaken(start, taken) != nil {
		t.Fatal("write the sequence that the earlier runner took")
	}
	return record
}

// After a restart of the machine, the runner reports "machine restarted": AgentEnded for an agent
// that had started, AgentStartFailed for a start that had not. The worktree stays for the resume.
func TestSurvivalMachineRestartReports(t *testing.T) {
	t.Parallel()
	w := newWorktreeFixture(t)
	worktree := w.worktreeOf(t, "worker-kept", "lgtm/builder-1-cccccc")
	root := claimTestRoot(t)
	buffer := &keeperBuffer{}
	r := survivalRunner(t, root, w.workspace, buffer)
	secret := make([]byte, keeperSecretBytes)
	socket := filepath.Join(os.TempDir(), keeperSocketPrefix+"gone", keeperSocketName)
	keptRecord(t, r, "worker-kept", "start-worked", worktree, "an-earlier-boot", socket, secret, 3, true)
	keptRecord(t, r, "lead-early", "start-early", w.lead, "an-earlier-boot", socket, secret, 0, false)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := r.Recover(ctx); err != nil {
		t.Fatalf("the runner did not recover: %v", err)
	}
	ended := buffer.wait(t, ctx, "the end of the started agent", func(e *linkv1.Event) bool {
		return e.GetAgentEnded().GetStartId() == "start-worked" || e.GetAgentStartFailed().GetStartId() == "start-worked"
	}).GetAgentEnded()
	if ended == nil || ended.GetReason() != survivalMachineRestarted {
		t.Fatal("the started agent was not reported ended with machine restarted")
	}
	if ended.GetWorktreeRemoved() {
		t.Fatal("the release removed the worktree after a restart of the machine")
	}
	requireFolder(t, worktree, true)
	failed := buffer.wait(t, ctx, "the failure of the unfinished start", func(e *linkv1.Event) bool {
		return e.GetAgentEnded().GetStartId() == "start-early" || e.GetAgentStartFailed().GetStartId() == "start-early"
	}).GetAgentStartFailed()
	if failed == nil || failed.GetReason() != survivalMachineRestarted {
		t.Fatal("the unfinished start was not reported failed with machine restarted")
	}
}

// A keeper that speaks another version of the keeper protocol gets EndNow. Its agent is reported
// ended with "runner updated".
func TestSurvivalOtherKeeperProtocolEnds(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	checkout := filepath.Join(root, "checkout")
	if os.Mkdir(checkout, 0o700) != nil {
		t.Fatal("make the start's folder")
	}
	buffer := &keeperBuffer{}
	r := survivalRunner(t, root, "", buffer)
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Fatal("read the boot identity")
	}
	secret := make([]byte, keeperSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal("make the keeper's secret")
	}
	socketDir, err := os.MkdirTemp(keeperSocketBase(), keeperSocketPrefix)
	if err != nil {
		t.Fatal("make the keeper's socket folder")
	}
	t.Cleanup(func() { removeKeeperSockets(socketDir) })
	socket := filepath.Join(socketDir, keeperSocketName)
	keptRecord(t, r, "lead-other", "start-other", checkout, boot, socket, secret, 2, false)

	// The keeper of another version holds the lease until it ends its agent.
	lease, err := openGuardLease(r.journalPath("start-other"), false)
	if err != nil || unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		t.Fatal("hold the keeper's lease")
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal("listen on the keeper's socket")
	}
	defer listener.Close()
	endNow := make(chan bool, 1)
	go func() {
		defer lease.Close()
		conn, err := listener.Accept()
		if err != nil {
			endNow <- false
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		first, err := readKeeperFrame(conn)
		if err != nil || first.GetAttach() == nil {
			endNow <- false
			return
		}
		_ = writeKeeperFrame(conn, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attached{Attached: &keeperv1.Attached{
			ProtocolVersion: keeperProtocolVersion + 1, AgentId: "lead-other", StartId: "start-other",
		}}})
		for {
			frame, err := readKeeperFrame(conn)
			if err != nil {
				endNow <- false
				return
			}
			if frame.GetEndNow() != nil {
				endNow <- true
				return
			}
		}
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := r.Recover(ctx); err != nil {
		t.Fatalf("the runner did not recover: %v", err)
	}
	if !<-endNow {
		t.Fatal("the runner did not send EndNow to the keeper of another version")
	}
	ended := buffer.wait(t, ctx, "the end of the agent", func(e *linkv1.Event) bool {
		return e.GetAgentEnded().GetStartId() == "start-other" || e.GetAgentStartFailed().GetStartId() == "start-other"
	}).GetAgentEnded()
	if ended == nil || ended.GetReason() != survivalRunnerUpdated {
		t.Fatal("the agent of the keeper of another version was not reported ended with runner updated")
	}
}

// olderBuild copies the runner program with one byte more, which is a program of another build
// that behaves the same.
func olderBuild(t *testing.T, helper, root string) string {
	t.Helper()
	data, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal("read the runner program")
	}
	path := filepath.Join(root, "older-runner")
	if os.WriteFile(path, append(data, 0), 0o700) != nil {
		t.Fatal("write the program of the older build")
	}
	return path
}

// keeperOf returns the keeper link of a start, or nil.
func keeperOf(r *Runner, start string) *keeperLink {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l := r.leads[start]; l != nil {
		return l.keeper
	}
	return nil
}

// After an update, a keeper of the older build hands its agent over when its turn has ended. A
// keeper of the current build resumes the same session without a turn and reports nothing. A
// message that arrives during the handover waits, and the resumed session answers it.
func TestSurvivalHandoverToCurrentBuild(t *testing.T) {
	t.Parallel()
	older := acpAutoScript().turn(runnerGoal).mark("first-read").wait("go").
		reply(acpFields{"stopReason": "end_turn"}).
		// The handover closes the input. The read then fails, and the agent exits.
		expect("session/prompt", nil)
	f := newKeeperFixture(t, older)
	current := f.build.helper
	f.build.helper = olderBuild(t, current, f.root)
	resumed := acpResumeScript(acpFields{
		"loadSession": true, "sessionCapabilities": acpFields{"resume": acpFields{}},
	}).expect(acpResumeMethod, nil).reply(acpFields{"configOptions": acpFixtureConfig("default", "local", "medium")}).
		config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
		turn(runnerNext).startReport(acpFixtureSession, runnerCleanReport(f.dir)).
		frame(runnerText("After the handover.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay")
	resumeLaunch := f.build.launch(t, f.root, "keeper-resumed.json", "fixture", resumed)
	data, err := json.Marshal(struct {
		Manual bool      `json:"manual_start_reports"`
		Steps  acpScript `json:"steps"`
	}{true, resumed})
	if err != nil || os.WriteFile(resumeLaunch.Args[0], data, 0o600) != nil {
		t.Fatal("write the scenario of the resumed session")
	}

	first, cancelFirst := f.open(t, "runner-run-one")
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	before := f.record(t, first)
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the older runner did not end: %v", err)
	}
	done()
	cancelFirst()

	// The current runner runs the program of the current build, and its next keeper resumes.
	f.build.helper, f.launch = current, resumeLaunch
	second, cancelSecond := f.open(t, "runner-run-two")
	defer cancelSecond()
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	f.buffer.wait(t, f.ctx, "the end of the first turn", func(e *linkv1.Event) bool {
		return e.GetTurnEnded().GetTurn() == 1 && e.GetTurnEnded().GetRunId() == "runner-run-two"
	})
	if err := second.WithInventory(func(starts *linkv1.AgentStarts) error {
		if len(starts.Starts) != 1 || !starts.Starts[0].GetKept() || !starts.Starts[0].GetProcessAlive() {
			t.Error("the first inventory must adopt the original live process")
		}
		if l := second.leads[runnerStart]; l == nil || l.keeper == nil || l.keeper.handover != nil {
			t.Error("the build change began before the first inventory was numbered")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	second.InventoryNumbered()
	if !guardFixtureWait(f.ctx, func() bool {
		link := keeperOf(second, runnerStart)
		second.mu.Lock()
		defer second.mu.Unlock()
		return link != nil && link.handover != nil
	}) {
		t.Fatal("the runner did not ask the keeper of the older build to hand over")
	}
	// The message waits in the runner until the keeper of the current build has the session.
	prompt := &linkv1.Command{Id: "prompt-after-update", Action: &linkv1.Command_Prompt{
		Prompt: &linkv1.Prompt{AgentId: runnerAgent, StartId: runnerStart, Turn: 2, Text: runnerNext},
	}}
	if outcome := run(t, f.ctx, second, prompt); outcome != runnerDone {
		t.Fatalf("the message during the handover ended with %s", outcome)
	}
	turn := f.buffer.wait(t, f.ctx, "the answer in the resumed session", func(e *linkv1.Event) bool {
		return e.GetTurnEnded().GetTurn() == 2
	}).GetTurnEnded()
	if turn.GetRunId() != "runner-run-two" || turn.GetOutcome() != runnerFinished {
		t.Fatal("the resumed session did not finish the next turn for the current runner")
	}
	after := f.record(t, second)
	if after.Phase != guardKept || after.KeeperPID == before.KeeperPID || !keeperAlive(after) {
		t.Fatal("no keeper of the current build holds the session")
	}
	f.buffer.mu.Lock()
	starts, ends := 0, 0
	text := runnerTurnText(f.buffer.rows, 2)
	for _, row := range f.buffer.rows {
		if row.GetAgentStarted() != nil {
			starts++
		}
		if row.GetAgentEnded() != nil || row.GetAgentStartFailed() != nil {
			ends++
		}
	}
	f.buffer.mu.Unlock()
	if starts != 1 || ends != 0 {
		t.Fatalf("the handover reported %d starts and %d ends, want the one start and no end", starts, ends)
	}
	if text != "After the handover." {
		t.Fatalf("the resumed session answered %q", text)
	}

	stop := &linkv1.Command{Id: "stop-after-update", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
	}}
	if outcome := run(t, f.ctx, second, stop); outcome != runnerDone {
		t.Fatalf("the stop ended with %s", outcome)
	}
	ended := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
	if ended.GetAgentEnded().GetReason() != reasonStopped {
		t.Fatal("the stop did not end the resumed agent with stopped")
	}
}
