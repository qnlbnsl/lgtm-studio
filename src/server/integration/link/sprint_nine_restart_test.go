package linktest

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks N4, N6 and the server's half of N5 of sprint 9: no agent is lost in a restart of
// the runner without the thread and the bell saying so, and a kill of the runner's whole process
// group leaves the machine able to reconnect (issue 1804).
//
// The bell itself is the website's. N5's browser half belongs to the website's own checks; this
// file checks the data that the bell reads: Agent.lost_at on the agents watch, set by the restart
// and cleared by each resume.
//
// Each case runs the real runner as a subprocess, so that a check can kill it. No case waits for a
// limit of the product.
//
// Since stage 1, part 1, each agent lives in a keeper that outlives the runner, and a restart of the
// runner alone keeps every agent ("A keeper per agent holds the harness session, and it outlives the
// runner" in docs/specs/2026-12-01-full-survival-design.md). A case that needs an agent lost
// therefore kills the agents' keepers with the runner, as a crash of both does. A kill of the
// runner's process group alone now keeps the agents, and the next runner adopts them.
func TestSprintNineRestart(t *testing.T) {
	t.Parallel()
	t.Run("LostAgentsNamed", parallel(testSprintNineLostAgents))
	t.Run("RunnerGroupKilled", parallel(testSprintNineRunnerGroupKilled))
	t.Run("EverythingKilled", parallel(testSprintNineEverythingKilled))
	t.Run("SupervisorKilled", parallel(testSprintNineSupervisorKilled))
}

// sprintNineCleanupBudget bounds the wait for an agent's group after its runner died. The
// supervisor's budget from the end of the session to the proof is 5.25 seconds, and it keeps 2
// seconds more to write the proof and exit. The rest is the check's polling.
const sprintNineCleanupBudget = 10 * time.Second

// sprintNineLost reports an agent that a restart of the runner ended.
func sprintNineLost(agent *webv1.Agent) bool {
	return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
		agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_RUNNER_RESTARTED && agent.LostAt != nil
}

// N4, with the server's half of N5. The runner and the three keepers are killed in the middle of a
// turn of a lead with two workers. After the restart all three are failed with "runner restarted"
// and carry lost_at,
// and the clean worktrees are removed in the recovery. Before the resume the lead's session
// receives nothing. After the owner resumes it, a new launch cannot inherit the old
// assignment's pending interruptions. Lost workers stay visible on the board.
func testSprintNineLostAgents(t *testing.T) {
	const goal = "sprint nine lost agents goal"
	tasks := []string{"sprint nine first lost builder task", "sprint nine second lost builder task"}
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		switch {
		case again:
		case openingGoal(start) == goal:
			config.Turns = [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "first", Arguments: sprintSevenStartArguments("builder", tasks[0], nil)}),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "second", Arguments: sprintSevenStartArguments("builder", tasks[1], nil)}),
				nineMark("working"), nineWait("never"),
			}}
		case slices.Contains(tasks, openingGoal(start)):
			config.Turns = [][]sprintNineAction{{nineText("the builder begins"), nineMark("busy"), nineWait("never")}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, goal)
	f.started(t, leadStart, "first")
	f.started(t, leadStart, "second")
	f.waitMarker(t, leadStart, "working")
	var workers, paths, branches []string
	kept := []string{leadStart}
	for _, task := range tasks {
		worker := f.workerWithTask(t, lead, task)
		workerStart, _ := f.startAgentOf(t, worker.GetId())
		f.waitMarker(t, workerStart, "busy")
		stored := f.worktreeOf(t, worker.GetId())
		workers = append(workers, worker.GetId())
		paths, branches = append(paths, stored.GetWorktreePath()), append(branches, stored.GetBranch())
		kept = append(kept, workerStart)
	}

	f.proc.kill(t)
	for _, start := range kept {
		killSurvivalKeeper(t, f.opts.StateDir, start)
	}
	receive(t, f.leg.done, "the killed runner's stream to close")
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted runner's stream")
	for _, id := range append([]string{lead}, workers...) {
		// A resume is offered once the restarted runner reported its past, as in check M4 of sprint 6.
		f.log.wait(t, sprintSixWait, "the agent to fail as restarted, carry the time of its loss and offer a resume", id,
			func(agent *webv1.Agent) bool { return sprintNineLost(agent) && agent.GetCanResume() })
		if sprintSixItem(f.thread(t, id), sprintSixNote(webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_RESTARTED)) == nil {
			t.Fatal("A lost agent's thread did not say that the runner restarted.")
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
	f.idle(t, lead)
	items := f.thread(t, lead)
	carry := sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetNumber() == reply.GetTurn() })
	if carry == nil || carry.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER ||
		carry.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO || carry.GetText() == "" {
		t.Fatal("The resume did not begin with the carry-on message of LGTM Studio.")
	}
	for _, worker := range workers {
		f.requireRefusedRecovery(t, lead, worker)
	}
	journal := f.journal(t, resumed)
	if prompts := sprintSixCalls(journal, "session/prompt"); len(prompts) != 1 || !strings.Contains(prompts[0].text(t), carry.GetText()) || len(sprintSixCalls(journal, "_session/steering")) != 0 {
		t.Fatal("The resumed lead received more than its opening request.")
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
// as an agent does that does not notice its runner's death, so only the supervisor or the
// check's own kill ends their groups. Each guard record is the one inside the start's keeper.
func (f *sprintNineFixture) runningTeam(t *testing.T, goal string) (lead, worker string, records []sprintNineGuardRecord) {
	t.Helper()
	task := goal + " builder task"
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		switch {
		case again:
		case openingGoal(start) == goal:
			config.Turns = [][]sprintNineAction{{
				nineLinger(),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				nineMark("working"), nineWait("never"),
			}}
		case openingGoal(start) == task:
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
	records = []sprintNineGuardRecord{survivalGuard(t, f.opts.StateDir, leadStart), survivalGuard(t, f.opts.StateDir, workerStart)}
	if records[0].AgentID != lead || records[1].AgentID != worker {
		t.Fatal("The guard records do not belong to the lead and its worker.")
	}
	return lead, worker, records
}

// requireRestarted waits until the next runner connected and the agents are failed with "runner
// restarted".
func (f *sprintNineFixture) requireRestarted(t *testing.T, agents ...string) {
	t.Helper()
	if f.restartOrExit(t) == nil {
		t.Fatalf("The next runner exited instead of connecting. Its output: %s", sprintNineRunnerLog(f.proc))
	}
	for _, id := range agents {
		f.log.wait(t, sprintSixWait, "the agent to fail as restarted", id, func(agent *webv1.Agent) bool {
			return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
				agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_RUNNER_RESTARTED
		})
	}
}

// N6, first part. The runner's whole process group is killed with SIGKILL while a worker runs.
// Since stage 1, part 1, each keeper leads a session of its own, so the kill reaches no agent
// ("A keeper per agent holds the harness session, and it outlives the runner" in
// docs/specs/2026-12-01-full-survival-design.md). Each agent's group lives on, the next runner
// connects, and the server adopts both agents into its run without failing them.
func testSprintNineRunnerGroupKilled(t *testing.T) {
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	lead, worker, records := f.runningTeam(t, "sprint nine runner group goal")
	oldRun := f.leg.observe().hello.runID
	if unix.Kill(-f.proc.pid, unix.SIGKILL) != nil {
		t.Fatal("Could not signal the runner's process group.")
	}
	receive(t, f.proc.done, "the killed runner to exit")
	receive(t, f.leg.done, "the killed runner's stream to close")
	for _, record := range records {
		if !sprintFiveGroupAlive(record.GroupID) || !lifecycleProcessAlive(record.SupervisorPID) {
			t.Fatal("An agent's group or supervisor ended with its runner's process group.")
		}
	}
	leg := f.restartOrExit(t)
	if leg == nil {
		t.Fatalf("The next runner exited instead of connecting. Its output: %s", sprintNineRunnerLog(f.proc))
	}
	newRun := leg.observe().hello.runID
	if newRun == "" || newRun == oldRun {
		t.Fatal("The next runner did not open the link with a new run.")
	}
	for _, id := range []string{lead, worker} {
		waitFor(t, sprintSixWait, "the inventory to adopt the kept start into the new run", func() bool {
			return f.survivalRun(t, id) == newRun
		})
		if agent := f.log.latest(id); agent.GetState() != webv1.AgentState_AGENT_STATE_WORKING ||
			!survivalNever(f.log.of(id), webv1.AgentState_AGENT_STATE_FAILED) {
			t.Fatal("An agent that its keeper kept did not stay working across the kill of the runner's group.")
		}
	}
	for _, record := range records {
		if !sprintFiveGroupAlive(record.GroupID) {
			t.Fatal("An agent's group ended when the next runner attached to its keeper.")
		}
	}
}

// N6, second part. Every process of the runner, of the keepers and of the agents is killed at
// once. The next runner proves each group gone by counting its members, and connects.
func testSprintNineEverythingKilled(t *testing.T) {
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	lead, worker, records := f.runningTeam(t, "sprint nine everything killed goal")
	keepers := []survivalKeeperRecord{survivalKeeperOf(t, f.opts.StateDir, records[0].StartID),
		survivalKeeperOf(t, f.opts.StateDir, records[1].StartID)}
	_ = unix.Kill(-f.proc.pid, unix.SIGKILL)
	for _, keeper := range keepers {
		// Each keeper was recorded by the runner for this check's own agents.
		_ = unix.Kill(keeper.KeeperPID, unix.SIGKILL)
	}
	for _, record := range records {
		// Each process was recorded by the runner for this check's own agents.
		_ = unix.Kill(record.SupervisorPID, unix.SIGKILL)
		_ = unix.Kill(-record.GroupID, unix.SIGKILL)
	}
	receive(t, f.proc.done, "the killed runner to exit")
	receive(t, f.leg.done, "the killed runner's stream to close")
	for _, record := range records {
		waitFor(t, sprintNineCleanupBudget, "the killed agent's group to end", func() bool {
			return !sprintFiveGroupAlive(record.GroupID) && !lifecycleProcessAlive(record.SupervisorPID)
		})
	}
	for _, keeper := range keepers {
		waitFor(t, sprintNineCleanupBudget, "the killed keeper to exit", func() bool { return !lifecycleProcessAlive(keeper.KeeperPID) })
	}
	f.requireRestarted(t, lead, worker)
}

// N6, third part. Only the supervisors, the keepers and the runner are killed. The next runner
// writes the line that names an agent, its start and its group, and exits. Each keeper is stopped
// first, so that it cannot act on its supervisor's death, and is killed after it.
func testSprintNineSupervisorKilled(t *testing.T) {
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	_, _, records := f.runningTeam(t, "sprint nine supervisor killed goal")
	var keepers []survivalKeeperRecord
	for _, record := range records {
		keeper := survivalKeeperOf(t, f.opts.StateDir, record.StartID)
		if unix.Kill(keeper.KeeperPID, unix.SIGSTOP) != nil {
			t.Fatal("Could not stop an agent's keeper.")
		}
		keepers = append(keepers, keeper)
	}
	for _, record := range records {
		if unix.Kill(record.SupervisorPID, unix.SIGKILL) != nil {
			t.Fatal("Could not signal an agent's supervisor.")
		}
	}
	for _, keeper := range keepers {
		if unix.Kill(keeper.KeeperPID, unix.SIGKILL) != nil {
			t.Fatal("Could not signal an agent's keeper.")
		}
	}
	if unix.Kill(f.proc.pid, unix.SIGKILL) != nil {
		t.Fatal("Could not signal the runner.")
	}
	for _, keeper := range keepers {
		waitFor(t, sprintNineCleanupBudget, "the killed keeper to exit", func() bool { return !lifecycleProcessAlive(keeper.KeeperPID) })
	}
	receive(t, f.proc.done, "the killed runner to exit")
	receive(t, f.leg.done, "the killed runner's stream to close")
	for _, record := range records {
		if !sprintFiveGroupAlive(record.GroupID) {
			t.Fatal("An agent's group ended without its supervisor, so the check cannot observe the next runner.")
		}
	}
	if f.restartOrExit(t) != nil {
		if !slices.ContainsFunc(records, func(record sprintNineGuardRecord) bool { return sprintFiveGroupAlive(record.GroupID) }) {
			t.Fatal("Every earlier agent ended by itself before the next runner connected, so the check could not observe the refusal.")
		}
		t.Fatalf("The next runner connected while an earlier agent's group still ran. Its output: %s", sprintNineRunnerLog(f.proc))
	}
	output := sprintNineRunnerLog(f.proc)
	named := slices.ContainsFunc(strings.Split(output, "\n"), func(line string) bool {
		return slices.ContainsFunc(records, func(record sprintNineGuardRecord) bool {
			return strings.Contains(line, record.AgentID) && strings.Contains(line, record.StartID) &&
				strings.Contains(line, strconv.Itoa(record.GroupID))
		})
	})
	if !named {
		t.Fatalf("The next runner exited without a line that names the agent, the start and the group that still runs. Its output: %s", output)
	}
}

// The failure belongs to the original recipient, even after that recipient has
// been relaunched. The saved outcome makes the refusal visible on the board.
func (f *sprintNineFixture) requireRefusedRecovery(t *testing.T, lead, worker string) {
	t.Helper()
	if n := len(sprintSevenNotices(f.thread(t, lead), worker)); n != 0 {
		t.Fatalf("The relaunched lead received %d stale messages.", n)
	}
	const query = ` FROM posts p JOIN model_policy_wakes w ON w.post_id=p.id WHERE w.agent_id=$1 AND p.author_agent_id=$2 AND p.action_required AND p.event_key LIKE 'recovery/%'`
	if n := scalar[int](t, f.db, "SELECT count(*)"+query, lead, worker); n != 1 {
		t.Fatalf("Got %d recovery posts for the lost worker, want one.", n)
	}
	var receipt webv1.ModelWakeOutcome
	if err := proto.Unmarshal(scalar[[]byte](t, f.db, "SELECT w.outcome"+query, lead, worker), &receipt); err != nil || receipt.GetRefusal() == 0 {
		t.Fatalf("Missing the delivery refusal for the lost worker (%v).", err)
	}
}
