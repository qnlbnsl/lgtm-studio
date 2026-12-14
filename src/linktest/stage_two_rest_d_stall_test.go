package linktest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	restDSweep = 250 * time.Millisecond
	restDWake  = "You have written nothing for 1 minute. Say what you are doing."
)

type restDStallFixture struct {
	*partThreeBFixture
	settings lgtmv1connect.SettingsServiceClient
}

func newRestDStallFixture(t *testing.T) *restDStallFixture {
	t.Helper()
	seven := newSprintSevenFixture(t, lifecycleOptions{server: func(options *servertest.Options) {
		options.Limits.AgentSweep = restDSweep
	}})
	return &restDStallFixture{
		partThreeBFixture: &partThreeBFixture{partThreeAFixture: &partThreeAFixture{
			sprintSevenFixture: seven,
			work:               lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(seven.server.HTTPClient), seven.server.URL),
		}},
		settings: lgtmv1connect.NewSettingsServiceClient(seven.server.HTTPClient, seven.server.URL),
	}
}

// D1 and D2 shorten the sweep interval and age only the inputs to the watch in the disposable
// database. The normal sweep still reads the owner's settings and sends commands to the real
// client. Starts and stand-in sessions can take these cases over 20 seconds under load.
func TestStageTwoRestDStallSettings(t *testing.T) {
	f := newRestDStallFixture(t)
	configureGovernedLead(t, f.sprintSixFixture, false)
	want := &webv1.StallWatch{
		On: true, WorkerMinutes: 10, LeadMinutes: 20, AssignedMinutes: 5, WakeOnce: true,
		ReplaceAfter: 3, UsageWaitMinutes: 5, UsageTries: 12, CrashRestarts: 1, TeamIdleMinutes: 60,
	}
	if got := f.stallSettings(t).GetStall(); !proto.Equal(got, want) {
		t.Errorf("A new server publishes stall settings %v. Want %v.", got, want)
	}
	f.setStall(t, func(watch *webv1.StallWatch) {
		watch.On = false
		watch.WorkerMinutes = 1
	})
	lead, worker, start, _, task := f.startTaskWorker(t, true)
	f.waitMarker(t, start, "first-turn")

	// Put the three inputs past their thresholds while the switch is off.
	f.ageAgent(t, worker, 2*time.Minute)
	f.ageAgent(t, lead, 21*time.Minute)
	f.ageAssignment(t, task, 6*time.Minute)
	restDAwaitSweep(t)
	if count := restDTextCount(f.thread(t, worker), "Say what you are doing."); count != 0 {
		t.Errorf("A silent worker got %d wakes with stall watch off.", count)
	}
	if count := restDTextCount(f.thread(t, lead), "Say what you are doing."); count != 0 {
		t.Errorf("A silent project lead got %d wakes with stall watch off.", count)
	}
	if count := restDTextCount(f.thread(t, lead), "has not started on task"); count != 0 {
		t.Errorf("The lead got %d assignment notices with stall watch off.", count)
	}

	f.ageAgent(t, worker, 50*time.Second)
	f.ageAgent(t, lead, 19*time.Minute)
	f.ageAssignment(t, task, 4*time.Minute)
	f.setStall(t, func(watch *webv1.StallWatch) { watch.On = true })
	restDAwaitSweep(t)
	if restDTextCount(f.thread(t, worker), "Say what you are doing.") != 0 ||
		restDTextCount(f.thread(t, lead), "Say what you are doing.") != 0 ||
		restDTextCount(f.thread(t, lead), "has not started on task") != 0 {
		t.Errorf("The stall watch acted before a configured threshold.")
	}
	f.ageAgent(t, worker, 65*time.Second)
	f.ageAgent(t, lead, 21*time.Minute)
	f.ageAssignment(t, task, 6*time.Minute)
	f.waitThread(t, worker, "the worker's one-minute wake", func(items []*webv1.ThreadItem) bool {
		return restDTextCount(items, restDWake) > 0
	})
	f.waitPrompt(t, start, "the wake delivered to the silent worker", restDWake)
	f.waitThread(t, lead, "the silent project lead's wake", func(items []*webv1.ThreadItem) bool {
		return restDTextCount(items, "You have written nothing for 20 minutes.") > 0
	})
	f.noticeWith(t, lead, worker, "the unstarted assignment notice", "has not started on task 1.1", "5 minutes")
	execute(t, f.db, "UPDATE agent_stalls SET woken_at = statement_timestamp() - interval '9 minutes' WHERE agent_id IN ($1, $2)", worker, lead)
	restDAwaitSweep(t)
	if count := restDTextCount(f.thread(t, lead), "has written nothing for 1 minute."); count != 0 {
		t.Errorf("The lead heard of the worker's silence before the wake interval ended.")
	}
	execute(t, f.db, "UPDATE agent_stalls SET woken_at = statement_timestamp() - interval '11 minutes' WHERE agent_id IN ($1, $2)", worker, lead)
	f.noticeWith(t, lead, worker, "the worker stall notice after the wake", "has written nothing for 1 minute.")
	// The current public contract has no stall entry for the bell. Observe the owner's recorded
	// stall with the rest of the watch's outcome.
	waitFor(t, sprintSixWait, "the recorded project lead stall for the owner", func() bool {
		return scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agent_stalls WHERE agent_id = $1 AND told_owner)", lead)
	})
	if count := restDTextCount(f.thread(t, worker), restDWake); count != 1 {
		t.Errorf("One silent turn has %d wakes. Want one.", count)
	}
	for _, notice := range []string{"has not started on task 1.1", "has written nothing for 1 minute."} {
		if count := restDTextCount(f.thread(t, lead), notice); count != 1 {
			t.Errorf("The lead has %d copies of the notice containing %q. Want one.", count, notice)
		}
	}
}

func TestStageTwoRestDStallReplacement(t *testing.T) {
	f := newRestDStallFixture(t)
	f.setStall(t, func(watch *webv1.StallWatch) {
		watch.WorkerMinutes = 1
		watch.WakeOnce = false
		watch.ReplaceAfter = 2
	})
	lead, worker, start, project, _ := f.startTaskWorker(t, false)
	f.waitMarker(t, start, "first-turn")
	f.ageAgent(t, worker, 2*time.Minute)
	f.noticeWith(t, lead, worker, "the first stall notice", "has written nothing for 1 minute.")
	if got := partThreeALabel(f.tasks(t, project), "1.1"); got.GetState() != webv1.TaskState_TASK_STATE_CLAIMED ||
		got.GetHolderAgentId() != worker {
		t.Errorf("After one stall, the same worker no longer holds the claimed task.")
	}

	f.release(t, start, "finish-first")
	f.idle(t, worker)
	if _, err := f.message(t, worker, "Continue the same task."); err != nil {
		t.Fatalf("The owner could not start the second turn: %v.", err)
	}
	f.waitMarker(t, start, "second-turn")
	f.ageAgent(t, worker, 2*time.Minute)
	f.noticeWith(t, lead, worker, "the notice of replacement", "stalled 2 times in a row", "returned task 1.1", "to the queue")
	f.log.wait(t, sprintSixWait, "the replaced worker to stop", worker, restDStopped)
	if got := partThreeALabel(f.tasks(t, project), "1.1"); got.GetState() != webv1.TaskState_TASK_STATE_QUEUED ||
		got.GetHolderAgentId() != "" {
		t.Errorf("The task is %v with holder %q after replacement. Want queued with no holder.", got.GetState(), got.GetHolderAgentId())
	}
}

func TestStageTwoRestDStallUsage(t *testing.T) {
	f := newRestDStallFixture(t)
	f.setStall(t, func(watch *webv1.StallWatch) {
		watch.UsageWaitMinutes = 1
		watch.UsageTries = 1
	})
	// The stand-in emits the same no-usage termination report on the first turn and the retry.
	f.mu.Lock()
	f.lifecycleFixture.scenario = func(id string, start *linkv1.StartAgent) []byte {
		var config map[string]any
		if err := json.Unmarshal(f.sprintSevenFixture.scenario(id, start), &config); err != nil {
			panic(err)
		}
		config["usage"] = map[string]any{"turns": []accountUsageTurn{{NoUsageLeft: true}, {NoUsageLeft: true}}}
		body, err := json.Marshal(config)
		if err != nil {
			panic(err)
		}
		return body
	}
	f.mu.Unlock()

	lead, start, _ := f.createLead(t, "Retry when the harness runs out of usage")
	limited := func(count int) {
		t.Helper()
		f.waitThread(t, lead, "the usage-limited turn", func(items []*webv1.ThreadItem) bool {
			return survivalNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_NO_USAGE_LEFT) >= count
		})
	}
	ageLatestLimit := func() {
		t.Helper()
		execute(t, f.db, `
UPDATE thread_items SET began_at = statement_timestamp() - interval '65 seconds'
WHERE agent_id = $1 AND note_kind = $2 AND turn = (SELECT last_turn FROM agents WHERE id = $1)`,
			lead, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_NO_USAGE_LEFT))
	}
	limited(1)
	restDAwaitSweep(t)
	if count := restDTextCount(f.thread(t, lead), "tries again after the usage limit"); count != 0 {
		t.Errorf("A usage retry arrived before its wait.")
	}
	ageLatestLimit()
	f.waitPrompt(t, start, "the usage retry in the stand-in", "tries again after the usage limit")
	limited(2)
	ageLatestLimit()
	f.log.wait(t, sprintSixWait, "the agent to stop after its only retry", lead, restDStopped)
	if count := restDTextCount(f.thread(t, lead), "tries again after the usage limit"); count != 1 {
		t.Errorf("The agent was retried %d times. Want one.", count)
	}
	// No public field carries this stop reason to the bell yet.
	if !scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agent_usage_waits WHERE agent_id = $1 AND tries = 1 AND given_up)", lead) {
		t.Errorf("The stop has no record that the usage retry was exhausted.")
	}
}

func TestStageTwoRestDStallCrash(t *testing.T) {
	f := newRestDStallFixture(t)
	exit := 1
	f.planMu.Lock()
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.SessionID = "stall-crash-" + start.GetAgentId()
		config.Sessions = []string{config.SessionID}
		config.Turns = [][]sprintSevenAction{{
			sevenMark("before-crash"), sevenWait("crash"), {sprintSixAction: sprintSixAction{Exit: &exit}},
		}}
		return config
	}
	f.planMu.Unlock()
	lead, first, _ := f.createLead(t, "Continue the conversation after a crash")
	f.release(t, first, "crash")
	var restarted string
	waitFor(t, sprintSixWait, "a second start after the harness process died", func() bool {
		restarted = scalar[string](t, f.db, "SELECT coalesce(start_id, '') FROM agents WHERE id = $1", lead)
		return restarted != "" && restarted != first
	})
	f.waitMarker(t, restarted, "before-crash")
	opened := sprintSixCalls(f.journal(t, restarted), "session/resume")
	if len(opened) != 1 || opened[0].params(t).SessionID != "stall-crash-"+lead {
		t.Errorf("The automatic restart did not resume the crashed agent's session once.")
	}
	f.waitPrompt(t, restarted, "the automatic resume message", "process died", "started it again on this conversation")
	f.release(t, restarted, "crash")
	f.log.wait(t, sprintSixWait, "the second crash to stay failed", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
			agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_PROCESS_ENDED
	})
	waitFor(t, sprintSixWait, "the watch to consider the second crash", func() bool {
		return scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agent_crash_restarts WHERE agent_id = $1 AND failed_start_id = $2)",
			lead, restarted)
	})
	if count := scalar[int](t, f.db, "SELECT count(*) FROM agent_crash_restarts WHERE agent_id = $1 AND resumed_start_id IS NOT NULL", lead); count != 1 {
		t.Errorf("The two crashes produced %d automatic restarts. Want one.", count)
	}
}

func TestStageTwoRestDStallIdleTeam(t *testing.T) {
	f := newRestDStallFixture(t)
	f.setStall(t, func(watch *webv1.StallWatch) { watch.TeamIdleMinutes = 5 })
	f.planMu.Lock()
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Idle team sprint", "goal": "Keep the team branch after shutdown."}}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "team", ArgumentsFile: "team-arguments"}),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "team-worker", Arguments: sprintSevenStartArguments(
					"builder", "Work with the team lead.", nil)}),
			}}
		}
		return config
	}
	f.planMu.Unlock()
	lead, leadStart, project := f.createLead(t, "Close the idle team")
	f.agree(t, project, leadStart)
	sprint := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.writeArguments(t, leadStart, "team-arguments", map[string]any{
		"role": "team_lead", "sprint_id": sprint, "work_area": "backend", "task": "Lead the sprint.",
	})
	team := partThreeAText(f.succeeded(t, leadStart, "team"), "worker_id")
	teamStart, start := f.startAgentOf(t, team)
	worker := partThreeAText(f.succeeded(t, teamStart, "team-worker"), "worker_id")
	f.idle(t, worker)
	f.idle(t, team)
	branch := start.GetWorktreeBranch()
	if branch == "" {
		t.Fatal("The started team has no branch.")
	}
	head := sprintSevenGit(t, f.checkout, "rev-parse", "refs/heads/"+branch)
	restDAwaitSweep(t)
	if got := f.log.latest(team).GetState(); got != webv1.AgentState_AGENT_STATE_IDLE {
		t.Errorf("The team lead is %s before the five-minute idle time. Want idle.", got)
	}
	f.ageAgent(t, team, 6*time.Minute)
	f.ageAgent(t, worker, 6*time.Minute)
	f.log.wait(t, sprintSixWait, "the idle team lead to stop", team, restDStopped)
	f.log.wait(t, sprintSixWait, "the idle team's worker to stop", worker, restDStopped)
	f.noticeWith(t, lead, team, "the project lead's idle closure notice", "was idle for 5 minutes", "Its branch stays.")
	if current := sprintSevenGit(t, f.checkout, "rev-parse", "refs/heads/"+branch); current != head {
		t.Errorf("The team branch changed from %s to %s on idle shutdown.", head, current)
	}
}

func (f *restDStallFixture) startTaskWorker(t *testing.T, holdLead bool) (lead, worker, workerStart, project, task string) {
	t.Helper()
	f.planMu.Lock()
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			turn := []sprintSevenAction{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Watch sprint", "goal": "Work on one task."}}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "tasks", ArgumentsFile: "task-arguments"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "worker", ArgumentsFile: "worker-arguments"}),
			}
			if holdLead {
				turn = append(turn, sevenWait("finish-lead"))
			}
			config.Turns = [][]sprintSevenAction{turn}
		} else {
			config.Turns = [][]sprintSevenAction{
				{sevenMark("first-turn"), sevenWait("finish-first")},
				{sevenMark("second-turn"), sevenWait("finish-second")},
			}
		}
		return config
	}
	f.planMu.Unlock()
	lead, leadStart, project := f.createLead(t, "Watch the worker and its assigned task")
	f.agree(t, project, leadStart)
	sprint := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	build := partThreeATask("Build the fixture", "other", []string{"fixture.go"})
	build["work_area"] = "backend"
	build["complexity_reason"] = "Implement and check one fixture."
	f.writeArguments(t, leadStart, "task-arguments", map[string]any{
		"sprint_id": sprint, "tasks": []any{build},
	})
	task = partThreeATaskIDs(t, f.succeeded(t, leadStart, "tasks"))["1.1"]
	f.writeArguments(t, leadStart, "worker-arguments", map[string]any{"role": "builder", "task_id": task})
	worker = partThreeAText(f.succeeded(t, leadStart, "worker"), "worker_id")
	workerStart, _ = f.startAgentOf(t, worker)
	// The worker's AgentStarted report sets its start time. The stand-in's marker can come before
	// the server applies that report, and a later report would undo the cases' ageing of the worker.
	waitFor(t, sprintSixWait, "the server to apply the worker's start", func() bool {
		return scalar[bool](t, f.db, "SELECT state = 'working' AND started_at IS NOT NULL FROM agents WHERE id = $1", worker)
	})
	return
}

func (f *restDStallFixture) stallSettings(t *testing.T) *webv1.ServiceSettings {
	t.Helper()
	views := partThreeASnapshot(t, "stall settings", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchServiceSettingsResponse], error) {
		return f.settings.WatchServiceSettings(ctx, connect.NewRequest(&webv1.WatchServiceSettingsRequest{}))
	}).GetAll().GetViews()
	if len(views) != 1 || views[0].GetSettings() == nil {
		t.Fatalf("The service settings watch returned %d views. Want one with settings.", len(views))
	}
	return views[0].GetSettings()
}

func (f *restDStallFixture) setStall(t *testing.T, change func(*webv1.StallWatch)) {
	t.Helper()
	settings := f.stallSettings(t)
	if settings.GetStall() == nil {
		t.Fatal("The service settings watch has no stall watch values.")
	}
	change(settings.Stall)
	if _, err := f.settings.SetServiceSettings(t.Context(), partThreeBKeyed(&webv1.SetServiceSettingsRequest{
		BaseRevision: settings.GetRevision(), Settings: settings,
	})); err != nil {
		t.Fatalf("The owner could not save the stall settings: %v.", err)
	}
}

func (f *restDStallFixture) ageAgent(t *testing.T, agent string, age time.Duration) {
	t.Helper()
	execute(t, f.db, `
UPDATE agents SET started_at = statement_timestamp() - $2::bigint * interval '1 second',
                  last_output_at = CASE WHEN last_output_at IS NULL THEN NULL
                    ELSE statement_timestamp() - $2::bigint * interval '1 second' END
WHERE id = $1`, agent, int64(age/time.Second))
	execute(t, f.db, `
UPDATE thread_items SET began_at = statement_timestamp() - $2::bigint * interval '1 second'
WHERE agent_id = $1`, agent, int64(age/time.Second))
}

func (f *restDStallFixture) ageAssignment(t *testing.T, task string, age time.Duration) {
	t.Helper()
	execute(t, f.db, `
UPDATE task_events SET at = statement_timestamp() - $2::bigint * interval '1 second'
WHERE task_id = $1 AND kind IN ($3, $4)`, task, int64(age/time.Second),
		int32(webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED), int32(webv1.TaskEventKind_TASK_EVENT_KIND_CLAIMED))
}

func restDTextCount(items []*webv1.ThreadItem, fragment string) int {
	count := 0
	for _, item := range items {
		if strings.Contains(item.GetText(), fragment) {
			count++
		}
	}
	return count
}

func restDStopped(agent *webv1.Agent) bool {
	return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
}

func restDAwaitSweep(t *testing.T) {
	t.Helper()
	select {
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	case <-time.After(3 * restDSweep):
	}
}
