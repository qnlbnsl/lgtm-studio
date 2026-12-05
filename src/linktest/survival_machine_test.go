package linktest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestSurvivalMachineRestart holds checks V6 and V7 of full survival
// (docs/specs/2026-12-01-full-survival-design.md, "Paired checks" and "A restart of the machine
// resumes the agents by themselves").
//
// A working lead, an idle worker and a message to the lead that waited for its delivery are left.
// Every process of the client, of the keepers and of the agents is killed, and the boot identity in
// the client's records is changed, as a restart of the machine does. The client has no test hook
// for its boot identity, so the check rewrites the records after the kill.
//
//   - Resumed (V6): after the start of the client, the lead works in a resumed session whose first
//     turn opens with the fixed message of a restart and then the waiting message, which starts
//     with the line that says it may be a repeat (issue 194). The worker is idle in its resumed
//     session, with its worktree kept. The lead receives no notice of the
//     worker's failure, and no agent carries lost_at.
//   - SignedOut (V7): the stand-in is described as signed out. The automatic resume is refused, the
//     agents are failed with "machine restarted" and carry lost_at, and the lead's notice of its
//     worker waits for the lead's resume, as in sprint 9.
func TestSurvivalMachineRestart(t *testing.T) {
	t.Run("Resumed", parallel(func(t *testing.T) { testSurvivalMachineRestart(t, true) }))
	t.Run("SignedOut", parallel(func(t *testing.T) { testSurvivalMachineRestart(t, false) }))
}

// survivalRestartText is the start of the fixed message of a restart, choice 7 of the design.
const survivalRestartText = "The machine restarted during your last turn"

// survivalRepeatText is the line before a message that a resume sends again although it may have
// reached the agent before the restart (issue 194).
const survivalRepeatText = "LGTM Studio sent this message before the restart, and it may be a repeat."

func testSurvivalMachineRestart(t *testing.T, signedIn bool) {
	goal, task, message := "survival machine goal", "survival machine builder task", "survival machine waiting message"
	if !signedIn {
		goal, task, message = "survival signed out goal", "survival signed out builder task", "survival signed out waiting message"
	}
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		if !again && openingGoal(start) == goal {
			config.Turns = [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				nineMark("working"), nineWait("never"),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "started")
	f.waitMarker(t, leadStart, "working")
	worker := f.workerWithTask(t, lead, task).GetId()
	workerStart, _ := f.startAgentOf(t, worker)
	f.log.wait(t, sprintSixWait, "the worker to answer its task and become idle", worker, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil
	})
	worktree := f.worktreeOf(t, worker).GetWorktreePath()
	// The worker's turn end reaches the working lead as a notice. The message is held only after it.
	steered := func(item *webv1.ThreadItem) bool {
		return item.GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED
	}
	f.waitThread(t, lead, "the notice of the worker's turn steered into the lead's turn", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(sprintSevenNotices(items, worker), steered)
	})
	notices := len(sprintSevenNotices(f.thread(t, lead), worker))
	f.release(t, leadStart, "hold-steer")
	if _, err := f.message(t, lead, message); err != nil {
		t.Fatalf("The message to the working lead was refused (%s).", connect.CodeOf(err))
	}
	f.waitMarker(t, leadStart, "steer-held")
	if !signedIn {
		f.describe(t, false)
	}

	// The machine restarts. Each process was recorded by the client for this check's own agents.
	var keepers []survivalKeeperRecord
	var guards []sprintNineGuardRecord
	for _, start := range []string{leadStart, workerStart} {
		keepers, guards = append(keepers, survivalKeeperOf(t, f.opts.StateDir, start)), append(guards, survivalGuard(t, f.opts.StateDir, start))
	}
	_ = unix.Kill(-f.proc.pid, unix.SIGKILL)
	for index := range keepers {
		_ = unix.Kill(keepers[index].KeeperPID, unix.SIGKILL)
		_ = unix.Kill(guards[index].SupervisorPID, unix.SIGKILL)
		_ = unix.Kill(-guards[index].GroupID, unix.SIGKILL)
	}
	receive(t, f.proc.done, "the killed client to exit")
	receive(t, f.leg.done, "the killed client's stream to close")
	for index := range keepers {
		waitFor(t, survivalKeeperBudget, "every process of the agents to end", func() bool {
			return !lifecycleProcessAlive(keepers[index].KeeperPID) && !lifecycleProcessAlive(guards[index].SupervisorPID) &&
				!sprintFiveGroupAlive(guards[index].GroupID)
		})
	}
	survivalNewBoot(t, f.opts.StateDir)
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the stream of the client after the restart of the machine")

	for _, id := range []string{lead, worker} {
		f.log.wait(t, sprintSixWait, "the agent to fail as machine restarted", id, func(agent *webv1.Agent) bool {
			return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
				agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_MACHINE_RESTARTED
		})
	}
	if survivalNotes(f.thread(t, lead), webv1.ThreadNoteKind_THREAD_NOTE_KIND_MACHINE_RESTARTED) != 1 {
		t.Fatal("The lead's thread does not say once that the machine restarted.")
	}
	if signedIn {
		testSurvivalResumedByItself(t, f, lead, worker, worktree, message, notices)
		return
	}

	// V7. The automatic resume is refused, which clears the mark to resume and keeps the loss.
	for _, id := range []string{lead, worker} {
		waitFor(t, sprintSixWait, "the refused automatic resume to clear the agent's mark", func() bool {
			return scalar[bool](t, f.db, "SELECT resume_mark IS NULL FROM agents WHERE id=$1", id)
		})
		agent := f.log.latest(id)
		if agent.GetState() != webv1.AgentState_AGENT_STATE_FAILED || agent.LostAt == nil || len(f.startsOf(id)) != 1 {
			t.Fatal("An agent was resumed while signed out, or lost the time of its loss.")
		}
	}
	// The lead's notice of its worker's refused resume waits for the lead's own resume. A waiting
	// notice is not in the thread until it is delivered.
	if len(sprintSevenNotices(f.thread(t, lead), worker)) != notices {
		t.Fatal("The lead's thread gained a notice of its worker before the lead's resume.")
	}
	if prompts := sprintSixCalls(f.journal(t, leadStart), "session/prompt"); len(prompts) != 1 {
		t.Fatal("The lead's session received a message after its goal before the owner resumed it.")
	}
	f.describe(t, true)
	if _, err := f.resume(t, lead, nil); err != nil {
		t.Fatalf("The owner's resume of the lead was refused (%s).", connect.CodeOf(err))
	}
	f.waitThread(t, lead, "the waiting notice of the worker delivered after the lead's resume", func(items []*webv1.ThreadItem) bool {
		heard := sprintSevenNotices(items, worker)
		return len(heard) == notices+1 && (heard[notices].GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED ||
			heard[notices].GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN)
	})
}

// testSurvivalResumedByItself checks V6 after the restart of the machine.
func testSurvivalResumedByItself(t *testing.T, f *sprintNineFixture, lead, worker, worktree, message string, notices int) {
	t.Helper()
	leadResumed, workerResumed := f.nextStart(t, lead, 1), f.nextStart(t, worker, 1)
	f.idle(t, lead)
	f.log.wait(t, sprintSixWait, "the worker to be idle in its resumed session", worker, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil
	})

	journal := f.journal(t, leadResumed)
	opened, prompts := sprintSixCalls(journal, "session/resume"), sprintSixCalls(journal, "session/prompt")
	if len(opened) != 1 || opened[0].params(t).SessionID != sprintNineSession(lead) || len(prompts) != 1 ||
		sprintSixIndex(journal, "session/prompt") < sprintSixIndex(journal, "session/resume") {
		t.Fatal("The lead was not resumed in its session with one opening message.")
	}
	text := prompts[0].text(t)
	if fixed, waiting := strings.Index(text, survivalRestartText), strings.Index(text, message); fixed < 0 || waiting < fixed ||
		strings.Count(text, message) != 1 {
		t.Fatal("The resumed lead's first turn does not open with the fixed message of a restart and then the waiting message.")
	}
	if !strings.Contains(text, survivalRepeatText+"\n"+message) {
		t.Fatal("The waiting message that the resume sent again does not start with the line that says it may be a repeat.")
	}
	items := f.thread(t, lead)
	if sprintSixItem(items, func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER &&
			item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO && strings.Contains(item.GetText(), survivalRestartText)
	}) == nil {
		t.Fatal("The lead's thread does not hold the fixed message of a restart from LGTM Studio.")
	}
	if sent := sprintSixItem(items, sprintSixUser(message)); sent == nil ||
		sent.GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_NOT_DELIVERED {
		t.Fatal("The waiting message was marked as not delivered instead of carried to the resume.")
	}
	if len(sprintSevenNotices(items, worker)) != notices {
		t.Fatal("The lead heard of the failure of a worker that resumed by itself.")
	}

	journal = f.journal(t, workerResumed)
	opened = sprintSixCalls(journal, "session/resume")
	if len(opened) != 1 || opened[0].params(t).SessionID != sprintNineSession(worker) || opened[0].params(t).CWD != worktree ||
		len(sprintSixCalls(journal, "session/prompt")) != 0 {
		t.Fatal("The worker was not resumed without a message in its session and its kept worktree.")
	}
	if _, err := os.Stat(worktree); err != nil {
		t.Fatal("The worker's worktree was removed after the restart of the machine.")
	}
	for _, id := range []string{lead, worker} {
		if f.log.latest(id).LostAt != nil {
			t.Fatal("An agent that resumed by itself carries the time of its loss.")
		}
	}
}

// survivalNewBoot rewrites the boot identity in the client's records of its starts, and in the
// records of the guards inside the keepers' folders, as a restart of the machine changes it. Only
// the two fields of the boot change. The records keep their mode, and the client reads them as
// records of an earlier boot.
func survivalNewBoot(t *testing.T, stateDir string) {
	t.Helper()
	runner := filepath.Join(stateDir, "runner")
	outer, _ := filepath.Glob(filepath.Join(runner, "*.json"))
	inner, _ := filepath.Glob(filepath.Join(runner, "k*", "runner", "*.json"))
	changed := 0
	for _, path := range append(outer, inner...) {
		data, err := os.ReadFile(path)
		var record map[string]json.RawMessage
		if err != nil || json.Unmarshal(data, &record) != nil {
			t.Fatal("Could not read a record of the client's runner.")
		}
		for _, field := range []string{"keeper_boot", "boot_identity"} {
			var boot string
			if json.Unmarshal(record[field], &boot) == nil && boot != "" {
				record[field] = json.RawMessage(`"00000000-0000-4000-8000-000000000000"`)
				changed++
			}
		}
		if data, err = json.Marshal(record); err != nil || os.WriteFile(path, data, 0o600) != nil {
			t.Fatal("Could not write a record of the client's runner.")
		}
	}
	if changed == 0 {
		t.Fatal("No record of the client's runner named a boot.")
	}
}
