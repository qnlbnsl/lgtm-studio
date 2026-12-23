package linktest

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestSurvivalUpdate is check V4 of full survival (docs/specs/2026-12-01-full-survival-design.md,
// "Paired checks" and "An update moves each agent onto the new program at its next idle moment").
// The runner is replaced by a build with another program hash while the lead works. The lead stays
// working until its turn ends. Then the stand-in receives a resume of the same session without a
// message, in a process under a keeper of the new build, and no thread item is added. A message
// after that is answered in the same session.
//
// The runner compares a keeper's program with the program that it starts its keepers with, which
// is the helper program of the fixture. The older build is that program with one byte more.
//
// Check V5, a keeper of another protocol version, is not here: the runner's protocol version is a
// constant of the agent supervisor, and no build of the fixture can speak another one. The agent supervisor's own test
// TestSurvivalOtherKeeperProtocolEnds covers the runner's half, and the server's automatic resume
// after "runner updated" is the same path as after "machine restarted", which V6 checks.
func TestSurvivalUpdate(t *testing.T) {
	t.Parallel()
	t.Run("NextIdleMoment", parallel(testSurvivalUpdateHandover))
}

func testSurvivalUpdateHandover(t *testing.T) {
	const goal, message = "survival update goal", "survival update message"
	const first = "survival update first turn."
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		if !again && openingGoal(start) == goal {
			config.Turns = [][]sprintNineAction{{nineMark("working"), nineWait("go"), nineText(first)}}
		}
		return config
	}
	current := f.tools.HelperExecutable
	older := filepath.Join(t.TempDir(), "lgtm-runner-older")
	program, err := os.ReadFile(current)
	if err != nil || os.WriteFile(older, append(program, 0), 0o700) != nil {
		t.Fatal("Could not write the older build of the runner's program.")
	}
	// The fixture's first runner runs with the current build. The runner of the older build
	// replaces it before any agent starts.
	if code := f.proc.terminate(t); code != 0 {
		t.Fatalf("The fixture's first runner exited with status %d, want 0. The end of its log: %s", code, survivalRunnerLog(f.proc))
	}
	receive(t, f.leg.done, "the first runner's stream to close")
	f.tools.HelperExecutable = older
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the stream of the runner of the older build")

	lead, leadStart, _ := f.createLead(t, goal)
	f.waitMarker(t, leadStart, "working")
	keeper := survivalKeeperOf(t, f.opts.StateDir, leadStart)
	if survivalProgram(keeper.KeeperPID) != older {
		t.Fatal("The keeper of the lead does not run the older build.")
	}
	// The update comes after the server knows that the lead works, so that the runner of the
	// current build finds a working lead and its inventory adopts the kept start. Without this
	// wait, the older runner could end before it delivered the start report. The new runner then
	// delivered that report, which set the run and the working state in one write, and the check
	// below read the watch before the watch showed the state (issue 1880).
	f.log.wait(t, sprintSixWait, "the server to show the lead working before the update", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING
	})

	// The update: the runner of the current build replaces the runner of the older build.
	// Check V1 requires a clean exit on SIGTERM. Here the exit status is only logged, because this
	// check is about the move to the new build.
	if code := f.proc.terminate(t); code != 0 {
		t.Logf("The runner of the older build exited with status %d. The end of its log: %s", code, survivalRunnerLog(f.proc))
	}
	receive(t, f.leg.done, "the older runner's stream to close")
	f.tools.HelperExecutable = current
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the stream of the runner of the current build")
	run := f.leg.observe().hello.runID
	waitFor(t, sprintSixWait, "the inventory to adopt the kept start into the new run", func() bool {
		return f.survivalRun(t, lead) == run
	})
	if agent := f.log.latest(lead); agent.GetState() != webv1.AgentState_AGENT_STATE_WORKING ||
		!survivalIsKeeper(keeper.KeeperPID) {
		t.Fatal("The lead did not stay working under its keeper of the older build while its turn ran.")
	}

	f.release(t, leadStart, "go")
	f.idle(t, lead)
	var moved survivalKeeperRecord
	for deadline := time.Now().Add(fixtureWait(t, sprintSixWait)); moved.KeeperPID == 0; time.Sleep(20 * time.Millisecond) {
		record, ok := readSurvivalKeeper(f.opts.StateDir, leadStart)
		if ok && record.Phase == survivalKeptPhase && record.KeeperPID != keeper.KeeperPID &&
			survivalProgram(record.KeeperPID) == current {
			moved = record
		} else if time.Now().After(deadline) {
			t.Fatalf("Timed out waiting for a keeper of the current build for the same start. The start's record: %+v (found %v), its keeper's program %q, the older keeper %d alive %v. The lead on the server: %s. The stand-in's journal: %s. The end of the runner's log: %s. The end of the keepers' log: %s",
				record, ok, survivalProgram(record.KeeperPID), keeper.KeeperPID, lifecycleProcessAlive(keeper.KeeperPID),
				scalar[string](t, f.db, "SELECT format('%s, start %s, run %s, failure %s', state, start_id, run_id, failure_reason) FROM agents WHERE id=$1", lead),
				survivalJournal(f.journal(t, leadStart)),
				survivalRunnerLog(f.proc), survivalKeepersLog(f.opts.StateDir))
		}
	}
	waitFor(t, sprintSixWait, "the older keeper to exit", func() bool { return !lifecycleProcessAlive(keeper.KeeperPID) })
	var resumed []sprintSixFrame
	waitFor(t, sprintSixWait, "the resume of the session under the keeper of the current build", func() bool {
		resumed = sprintSixCalls(f.journal(t, leadStart), "session/resume")
		return len(resumed) > 0
	})
	journal := f.journal(t, leadStart)
	if len(resumed) != 1 || resumed[0].params(t).SessionID != sprintNineSession(lead) ||
		resumed[0].params(t).CWD != sprintSixCalls(journal, "session/new")[0].params(t).CWD {
		t.Fatal("The keeper of the current build did not resume the same session once in the same folder.")
	}
	if prompts := sprintSixCalls(journal, "session/prompt"); len(prompts) != 1 ||
		sprintSixIndex(journal, "session/prompt") > sprintSixIndex(journal, "session/resume") {
		t.Fatal("The resume of the handover wrote a message into the session.")
	}
	items := f.thread(t, lead)
	if agent := f.log.latest(lead); !sprintFiveIdle(agent) || len(f.startsOf(lead)) != 1 ||
		!survivalNever(f.log.of(lead), webv1.AgentState_AGENT_STATE_FAILED, webv1.AgentState_AGENT_STATE_STOPPED) {
		t.Fatal("The handover changed the lead's state or started it again.")
	}
	survivalPieces(t, "lead's first turn", sprintFiveJoinedText(sprintFiveAgentItems(items, 1)), first)

	reply, err := f.message(t, lead, message)
	if err != nil {
		t.Fatalf("The message after the handover was refused (%s).", connect.CodeOf(err))
	}
	f.waitThread(t, lead, "the answer to the message after the handover", func(items []*webv1.ThreadItem) bool {
		return len(sprintFiveAgentItems(items, reply.GetTurn())) > 0
	})
	f.idle(t, lead)
	last := items[len(items)-1].GetNumber()
	if added := survivalCount(f.thread(t, lead), func(item *webv1.ThreadItem) bool {
		return item.GetNumber() > last && item.GetTurn() != reply.GetTurn()
	}); added != 0 {
		t.Fatalf("The thread gained %d items outside the new message's turn, want none from the handover.", added)
	}
	prompts := sprintSixCalls(f.journal(t, leadStart), "session/prompt")
	if len(prompts) != 2 || prompts[1].params(t).SessionID != sprintNineSession(lead) || prompts[1].text(t) != message {
		t.Fatal("The message after the handover was not written into the same session.")
	}
}

// survivalProgram returns the program file of a living process, as its command line names it.
func survivalProgram(pid int) string {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return ""
	}
	return string(bytes.SplitN(data, []byte{0}, 2)[0])
}

// survivalRunnerLog returns the end of a runner subprocess's log, for a failure's message.
func survivalRunnerLog(p *lifecycleProcess) string {
	data, _ := os.ReadFile(filepath.Join(p.control, "runner.log"))
	return string(data[max(0, len(data)-2048):])
}

// survivalJournal names the methods of a stand-in's journal in order, for a failure's message. A
// reply that the stand-in sent is marked.
func survivalJournal(frames []sprintSixFrame) string {
	methods := make([]string, 0, len(frames))
	for _, frame := range frames {
		method := frame.Method
		if frame.Sent {
			method = "sent:" + method
		}
		methods = append(methods, method)
	}
	return strings.Join(methods, ", ")
}

// survivalKeepersLog returns the end of the log that the keepers of a runner's state folder write,
// for a failure's message.
func survivalKeepersLog(stateDir string) string {
	data, _ := os.ReadFile(filepath.Join(stateDir, "keepers.log"))
	return string(data[max(0, len(data)-4096):])
}

// survivalCount counts the items that match.
func survivalCount[T any](items []T, match func(T) bool) int {
	count := 0
	for _, item := range items {
		if match(item) {
			count++
		}
	}
	return count
}
