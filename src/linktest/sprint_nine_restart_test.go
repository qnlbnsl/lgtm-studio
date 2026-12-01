package linktest

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks N4, N6 and the server's half of N5 of sprint 9: no agent is lost in a restart of
// the client without the thread and the bell saying so, and a kill of the client's whole process
// group leaves the machine able to reconnect (issue 1804).
//
// The bell itself is the website's. N5's browser half belongs to the website's own checks; this
// file checks the data that the bell reads: Agent.lost_at on the agents watch, set by the restart
// and cleared by each resume.
//
// Each case runs the real client as a subprocess, so that a check can kill it. No case waits for a
// limit of the product.
func TestSprintNineRestart(t *testing.T) {
	t.Run("LostAgentsNamed", parallel(testSprintNineLostAgents))
	t.Run("ClientGroupKilled", parallel(testSprintNineClientGroupKilled))
	t.Run("EverythingKilled", parallel(testSprintNineEverythingKilled))
	t.Run("SupervisorKilled", parallel(testSprintNineSupervisorKilled))
}

// sprintNineCleanupBudget bounds the wait for an agent's group after its client died. The
// supervisor's budget from the end of the session to the proof is 5.25 seconds, and it keeps 2
// seconds more to write the proof and exit. The rest is the check's polling.
const sprintNineCleanupBudget = 10 * time.Second

// sprintNineLost reports an agent that a restart of the client ended.
func sprintNineLost(agent *webv1.Agent) bool {
	return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
		agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_CLIENT_RESTARTED && agent.LostAt != nil
}

// N4, with the server's half of N5. The client is killed in the middle of a turn of a lead with
// two workers. After the restart all three are failed with "client restarted" and carry lost_at,
// and the clean worktrees are removed in the recovery. Before the resume the lead's session
// receives nothing. After "Resume", the lead's session receives the carry-on message, and then one
// notice for each worker, in order, and no notice is marked as not delivered. Once the lead and
// both workers are resumed, no agent of the project carries lost_at.
func testSprintNineLostAgents(t *testing.T) {
	const goal = "sprint nine lost agents goal"
	tasks := []string{"sprint nine first lost builder task", "sprint nine second lost builder task"}
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		switch {
		case again:
		case start.GetGoal() == goal:
			config.Turns = [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "first", Arguments: sprintSevenStartArguments("builder", tasks[0], nil)}),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "second", Arguments: sprintSevenStartArguments("builder", tasks[1], nil)}),
				nineMark("working"), nineWait("never"),
			}}
		case slices.Contains(tasks, start.GetGoal()):
			config.Turns = [][]sprintNineAction{{nineText("the builder begins"), nineMark("busy"), nineWait("never")}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, goal)
	f.started(t, leadStart, "first")
	f.started(t, leadStart, "second")
	f.waitMarker(t, leadStart, "working")
	var workers, paths, branches []string
	for _, task := range tasks {
		worker := f.workerWithTask(t, lead, task)
		workerStart, _ := f.startAgentOf(t, worker.GetId())
		f.waitMarker(t, workerStart, "busy")
		stored := f.worktreeOf(t, worker.GetId())
		workers = append(workers, worker.GetId())
		paths, branches = append(paths, stored.GetWorktreePath()), append(branches, stored.GetBranch())
	}

	f.proc.kill(t)
	receive(t, f.leg.done, "the killed client's stream to close")
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted client's stream")
	for _, id := range append([]string{lead}, workers...) {
		// A resume is offered once the restarted client reported its past, as in check M4 of sprint 6.
		f.log.wait(t, sprintSixWait, "the agent to fail as restarted, carry the time of its loss and offer a resume", id,
			func(agent *webv1.Agent) bool { return sprintNineLost(agent) && agent.GetCanResume() })
		if sprintSixItem(f.thread(t, id), sprintSixNote(webv1.ThreadNoteKind_THREAD_NOTE_KIND_CLIENT_RESTARTED)) == nil {
			t.Fatal("A lost agent's thread did not say that the client restarted.")
		}
	}
	for index, worker := range workers {
		f.log.wait(t, sprintSixWait, "the lost worker's removed worktree to leave its record", worker, func(agent *webv1.Agent) bool {
			return sprintNineLost(agent) && agent.WorktreePath == nil
		})
		if !sprintNineMissing(paths[index]) {
			t.Fatal("The clean worktree of a lost worker was not removed in the recovery.")
		}
		if sprintNineBranchCommit(t, f.checkout, branches[index]) == "" {
			t.Fatal("A lost worker's branch was deleted with its worktree.")
		}
	}
	if starts := f.startsOf(lead); len(starts) != 1 {
		t.Fatal("The lead was started again before the owner resumed it.")
	}
	first := f.journal(t, leadStart)
	if len(sprintSixCalls(first, "session/prompt")) != 1 || len(sprintSixCalls(first, "_session/steering")) != 0 {
		t.Fatal("The lead's session received a message after its goal, before the owner resumed it.")
	}

	reply, err := f.resume(t, lead, nil)
	if err != nil || reply.GetTurn() == 0 {
		t.Fatalf("The resume of the lost lead was refused (%s).", connect.CodeOf(err))
	}
	if latest := f.log.wait(t, sprintSixWait, "the resumed lead to leave the lost agents", lead, func(agent *webv1.Agent) bool {
		return agent.LostAt == nil
	}); latest.GetState() == webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatal("The resumed lead stayed failed.")
	}
	resumed := f.nextStart(t, lead, 1)
	delivered := func(item *webv1.ThreadItem) bool {
		return item.GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED ||
			item.GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN
	}
	f.waitThread(t, lead, "a delivered notice of each lost worker", func(items []*webv1.ThreadItem) bool {
		for _, worker := range workers {
			if !slices.ContainsFunc(sprintSevenNotices(items, worker), delivered) {
				return false
			}
		}
		return true
	})
	f.idle(t, lead)
	items := f.thread(t, lead)
	carry := sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetNumber() == reply.GetTurn() })
	if carry == nil || carry.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER ||
		carry.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO || carry.GetText() == "" {
		t.Fatal("The resume did not begin with the carry-on message of LGTM Studio.")
	}
	var notices []*webv1.ThreadItem
	for _, worker := range workers {
		heard := sprintSevenNotices(items, worker)
		if len(heard) != 1 {
			t.Fatalf("The lead's thread holds %d notices of a lost worker, want one.", len(heard))
		}
		if heard[0].GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_NOT_DELIVERED || heard[0].GetNumber() < carry.GetNumber() {
			t.Fatal("A notice of a lost worker was marked as not delivered, or came before the carry-on message.")
		}
		notices = append(notices, heard[0])
	}
	slices.SortFunc(notices, func(a, b *webv1.ThreadItem) int { return int(a.GetNumber()) - int(b.GetNumber()) })

	var received []string
	for _, frame := range f.journal(t, resumed) {
		if frame.Method == "session/prompt" || frame.Method == "_session/steering" {
			received = append(received, frame.text(t))
		}
	}
	want := []*webv1.ThreadItem{carry, notices[0], notices[1]}
	if len(received) != len(want) {
		t.Fatalf("The resumed lead's session received %d messages, want the carry-on message and one notice for each worker.", len(received))
	}
	for index, item := range want {
		if !strings.Contains(received[index], strings.TrimSpace(item.GetText())) {
			t.Fatalf("Message %d of the resumed lead's session is not the carry-on message followed by the notices in their order.", index+1)
		}
	}

	// The server's half of N5: the project's lost agents leave the bell's data only when each was
	// resumed.
	for _, worker := range workers {
		if f.log.latest(worker).LostAt == nil {
			t.Fatal("A lost worker lost its mark when its lead was resumed.")
		}
	}
	for _, worker := range workers {
		if _, err := f.resume(t, worker, nil); err != nil {
			t.Fatalf("The resume of a lost worker was refused (%s).", connect.CodeOf(err))
		}
		f.log.wait(t, sprintSixWait, "the resumed worker to leave the lost agents", worker, func(agent *webv1.Agent) bool {
			return agent.LostAt == nil
		})
	}
	for _, agent := range f.snapshot(t) {
		if agent.GetProjectId() == project && agent.LostAt != nil {
			t.Fatal("An agent of the project carries the time of its loss after every agent was resumed.")
		}
	}
}

// runningTeam starts a lead whose turn keeps working and one worker that keeps working, and
// returns their guard records, the lead's first. Both stand-ins outlive the end of their input,
// as an agent does that does not notice its client's death, so only the supervisor or the
// check's own kill ends their groups.
func (f *sprintNineFixture) runningTeam(t *testing.T, goal string) (lead, worker string, records []sprintNineGuardRecord) {
	t.Helper()
	task := goal + " builder task"
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		switch {
		case again:
		case start.GetGoal() == goal:
			config.Turns = [][]sprintNineAction{{
				nineLinger(),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				nineMark("working"), nineWait("never"),
			}}
		case start.GetGoal() == task:
			config.Turns = [][]sprintNineAction{{nineLinger(), nineMark("busy"), nineWait("never")}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "started")
	f.waitMarker(t, leadStart, "working")
	worker = f.workerWithTask(t, lead, task).GetId()
	workerStart, _ := f.startAgentOf(t, worker)
	f.waitMarker(t, workerStart, "busy")
	f.workingWorker(t, worker)
	records = []sprintNineGuardRecord{f.guarded(t, leadStart), f.guarded(t, workerStart)}
	if records[0].AgentID != lead || records[1].AgentID != worker {
		t.Fatal("The guard records do not belong to the lead and its worker.")
	}
	return lead, worker, records
}

// requireRestarted waits until the next client connected and the agents are failed with "client
// restarted".
func (f *sprintNineFixture) requireRestarted(t *testing.T, agents ...string) {
	t.Helper()
	if f.restartOrExit(t) == nil {
		t.Fatalf("The next client exited instead of connecting. Its output: %s", sprintNineClientLog(f.proc))
	}
	for _, id := range agents {
		f.log.wait(t, sprintSixWait, "the agent to fail as restarted", id, func(agent *webv1.Agent) bool {
			return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
				agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_CLIENT_RESTARTED
		})
	}
}

// N6, first part. The client's whole process group is killed with SIGKILL while a worker runs.
// Each agent's group ends within the supervisor's cleanup budget, the next client connects, and
// the agents are failed with "client restarted".
func testSprintNineClientGroupKilled(t *testing.T) {
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	lead, worker, records := f.runningTeam(t, "sprint nine client group goal")
	if unix.Kill(-f.proc.pid, unix.SIGKILL) != nil {
		t.Fatal("Could not signal the client's process group.")
	}
	receive(t, f.proc.done, "the killed client to exit")
	receive(t, f.leg.done, "the killed client's stream to close")
	for _, record := range records {
		waitFor(t, sprintNineCleanupBudget, "an agent's group to end after its client's whole group was killed", func() bool {
			return !sprintFiveGroupAlive(record.GroupID)
		})
	}
	f.requireRestarted(t, lead, worker)
}

// N6, second part. Every process of the client and of the agents is killed at once. The next
// client proves each group gone by counting its members, and connects.
func testSprintNineEverythingKilled(t *testing.T) {
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	lead, worker, records := f.runningTeam(t, "sprint nine everything killed goal")
	_ = unix.Kill(-f.proc.pid, unix.SIGKILL)
	for _, record := range records {
		// Each process was recorded by the client for this check's own agents.
		_ = unix.Kill(record.SupervisorPID, unix.SIGKILL)
		_ = unix.Kill(-record.GroupID, unix.SIGKILL)
	}
	receive(t, f.proc.done, "the killed client to exit")
	receive(t, f.leg.done, "the killed client's stream to close")
	for _, record := range records {
		waitFor(t, sprintNineCleanupBudget, "the killed agent's group to end", func() bool {
			return !sprintFiveGroupAlive(record.GroupID) && !lifecycleProcessAlive(record.SupervisorPID)
		})
	}
	f.requireRestarted(t, lead, worker)
}

// N6, third part. Only the supervisors and the client are killed. The next client writes the line
// that names an agent, its start and its group, and exits.
func testSprintNineSupervisorKilled(t *testing.T) {
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	_, _, records := f.runningTeam(t, "sprint nine supervisor killed goal")
	for _, record := range records {
		if unix.Kill(record.SupervisorPID, unix.SIGKILL) != nil {
			t.Fatal("Could not signal an agent's supervisor.")
		}
	}
	if unix.Kill(f.proc.pid, unix.SIGKILL) != nil {
		t.Fatal("Could not signal the client.")
	}
	receive(t, f.proc.done, "the killed client to exit")
	receive(t, f.leg.done, "the killed client's stream to close")
	for _, record := range records {
		if !sprintFiveGroupAlive(record.GroupID) {
			t.Fatal("An agent's group ended without its supervisor, so the check cannot observe the next client.")
		}
	}
	if f.restartOrExit(t) != nil {
		t.Fatalf("The next client connected while an earlier agent's group still ran. Its output: %s", sprintNineClientLog(f.proc))
	}
	output := sprintNineClientLog(f.proc)
	named := slices.ContainsFunc(strings.Split(output, "\n"), func(line string) bool {
		return slices.ContainsFunc(records, func(record sprintNineGuardRecord) bool {
			return strings.Contains(line, record.AgentID) && strings.Contains(line, record.StartID) &&
				strings.Contains(line, strconv.Itoa(record.GroupID))
		})
	})
	if !named {
		t.Fatalf("The next client exited without a line that names the agent, the start and the group that still runs. Its output: %s", output)
	}
}
