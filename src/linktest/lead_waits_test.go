package linktest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	// leadWaitsFirst shortens the two minutes between the beginning of a worker's wait and the
	// first notice to its lead, through the field WorkerWaitFirst of app.Limits.
	leadWaitsFirst = 3 * time.Second
	leadWaitsSweep = 250 * time.Millisecond
)

// leadWaitsEdit asks to change a file of the session's folder in the shape of the Claude Code
// adapter 0.113.0: the tool call of the kind edit with the file's path, then a request without a
// kind, and the options allow-once, allow-with-updates and reject.
func leadWaitsEdit(call, path string) map[string]any {
	input := map[string]any{"file_path": path, "old_string": "a", "new_string": "b"}
	return map[string]any{
		"update":    map[string]any{"toolCallId": call, "title": "Edit " + path, "kind": "edit", "status": "pending", "rawInput": input},
		"tool_call": map[string]any{"toolCallId": call, "title": "Edit " + path, "rawInput": input},
		"options":   stageOneOptions("allow-once", "allow_once", "allow-with-updates", "allow_always", "reject", "reject_once"),
	}
}

// leadWaitsAction matches a permission request of the agent of the action.
func leadWaitsAction(agentID string, action webv1.RequestAction) func(*webv1.Request) bool {
	return func(request *webv1.Request) bool {
		return request.GetAgentId() == agentID && request.GetPermission().GetAction() == action
	}
}

// TestLeadAnswersItsWaitingWorker is the paired check of issue 1904. The lead and its builder run
// at the project's default level, Automatic review, at which the lead changes files of the
// builder's folder without asking but would ask before a command.
//
//   - The builder asks to change a file and waits. The idle lead gets one notice that names the
//     builder and the request, no sooner than the shortened first interval after the builder asked.
//   - The turn that the notice begins reads the builder in list_workers as waiting for an answer
//     that the lead can give, and answers it with answer_worker. The builder's call goes on.
//   - The builder then asks to run a command. The lead is refused, because its own level would ask,
//     and gets no notice of it past the first interval. The owner answers it, and the builder's
//     call goes on.
//   - The records name the lead and the owner as the answerers.
func TestLeadAnswersItsWaitingWorker(t *testing.T) {
	const goal = "lead answers goal"
	const task = "lead answers builder task"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{server: func(o *servertest.Options) {
		o.Limits.AgentSweep = leadWaitsSweep
		o.Limits.WorkerWaitFirst = leadWaitsFirst
	}})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		switch start.GetGoal() {
		case goal:
			config.Turns = [][]sprintSevenAction{
				{
					sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
					sevenText("the lead started its builder"),
				},
				{
					sevenCall(sprintSevenCall{Tool: "list_workers", Result: "waiting-list"}),
					sevenCall(sprintSevenCall{Tool: "answer_worker", Result: "answered-edit", ArgumentsFile: "answer-edit"}),
					sevenCall(sprintSevenCall{Tool: "answer_worker", Result: "refused-run", ArgumentsFile: "answer-run"}),
					sevenText("the lead answered what it may"),
				},
			}
		case task:
			config.Turns = [][]sprintSevenAction{{
				sevenText("the builder begins"),
				stageOneAsk("edit", leadWaitsEdit("toolu_edit", "notes.md")),
				stageOneAsk("run", stageOneClaudeCommand("toolu_release", "make release")),
				sevenText("the builder is done"),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)
	workerStart := scalar[string](t, f.db, "SELECT start_id FROM agents WHERE id=$1", worker.GetId())

	asked := f.waitRequest(t, "the builder's open request to change notes.md",
		stageOneOpen(leadWaitsAction(worker.GetId(), webv1.RequestAction_REQUEST_ACTION_EDIT)))
	notices := f.notices(t, lead, worker.GetId(), "the lead's notice of its waiting builder")
	if len(notices) != 1 {
		t.Fatalf("The lead got %d notices about its waiting builder, want 1.", len(notices))
	}
	text := notices[0].GetText()
	for _, part := range []string{"1 of your workers waits for an answer that you can give.", worker.GetName() + " (builder) asks to change files",
		"Your level allows you to answer it with answer_worker.", "The request is " + asked.GetId() + "."} {
		if !strings.Contains(text, part) {
			t.Fatalf("The notice %q lacks %q.", text, part)
		}
	}
	if told, began := notices[0].GetBeganAt().AsTime(), asked.GetAskedAt().AsTime(); told.Before(began.Add(leadWaitsFirst)) {
		t.Fatalf("The notice came %s after the builder asked, before the first interval of %s.", told.Sub(began), leadWaitsFirst)
	}

	// The turn that the notice began reads the builder as waiting for the lead's answer.
	record := f.record(t, leadStart, "waiting-list")
	requireSprintSevenGiven(t, record)
	type wait struct {
		Kind, Action, Answerer string
		RequestID              string `json:"request_id"`
		OpenRequests           int    `json:"open_requests"`
	}
	var listed struct {
		Workers []struct {
			WorkerID string `json:"worker_id"`
			State    string `json:"state"`
			Wait     wait   `json:"wait"`
			Requests []wait `json:"requests"`
		} `json:"workers"`
	}
	if !record.succeeded() || json.Unmarshal([]byte(record.text()), &listed) != nil || len(listed.Workers) != 1 {
		t.Fatalf("list_workers returned %s %s, want the one builder.", record.Result, record.Error)
	}
	if got := listed.Workers[0]; got.WorkerID != worker.GetId() || got.State != "waiting" || got.Wait.Kind != "permission" ||
		got.Wait.Action != "edit" || got.Wait.Answerer != "lead" || got.Wait.RequestID != asked.GetId() || got.Wait.OpenRequests != 1 ||
		len(got.Requests) != 1 || got.Requests[0] != got.Wait {
		t.Fatalf("list_workers listed the builder as %+v, want it waiting for the lead's answer to the edit.", got)
	}

	// The lead allows the edit, and the builder's call goes on.
	f.writeArguments(t, leadStart, "answer-edit", map[string]any{"request_id": asked.GetId(), "decision": "allow"})
	if answered := f.record(t, leadStart, "answered-edit"); !answered.succeeded() || !strings.Contains(answered.text(), `"decision":"allow"`) {
		t.Fatalf("answer_worker returned %s %s, want the edit allowed.", answered.Result, answered.Error)
	}
	if step := f.step(t, workerStart, "edit"); step.Outcome != "selected" || step.Option != "allow-once" {
		t.Fatalf("The stand-in received %s %q for the lead's allow, want allow-once.", step.Outcome, step.Option)
	}
	edit := f.waitRequest(t, "the edit closed as allowed", stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED,
		leadWaitsAction(worker.GetId(), webv1.RequestAction_REQUEST_ACTION_EDIT)))
	if by := edit.GetAnswer().GetBy(); by != webv1.RequestAnswerer_REQUEST_ANSWERER_LEAD {
		t.Fatalf("The edit's record names %s as the answerer, want the lead.", by)
	}

	// The command is beyond the lead's own level: the lead is refused and the owner answers.
	run := f.waitRequest(t, "the builder's open request for make release", stageOneOpen(stageOneCommand(worker.GetId(), "make release")))
	f.writeArguments(t, leadStart, "answer-run", map[string]any{"request_id": run.GetId(), "decision": "allow"})
	if refused := f.record(t, leadStart, "refused-run"); !refused.refused() || !strings.Contains(refused.text(), "only the owner can allow it") {
		t.Fatalf("answer_worker of the command returned %s %s, want the refusal for the owner.", refused.Result, refused.Error)
	}
	f.requireOpenRequest(t, run.GetId())

	// The command, which only the owner can allow, sends the lead no notice past the first interval.
	time.Sleep(leadWaitsFirst + 4*leadWaitsSweep)
	if again := leadWaitNotices(f.notices(t, lead, worker.GetId(), "the lead's notices")); len(again) != 1 {
		t.Fatalf("The lead got %d notices of waits of its builder, want 1.", len(again))
	}
	answered := f.decide(t, run, webv1.RequestDecision_REQUEST_DECISION_ALLOW, nil)
	if answered.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED || answered.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER {
		t.Fatalf("The owner's answer closed the command as %s by %s.", answered.GetOutcome(), answered.GetAnswer().GetBy())
	}
	if step := f.step(t, workerStart, "run"); step.Outcome != "selected" || step.Option != "allow-once" {
		t.Fatalf("The stand-in received %s %q for the owner's allow, want allow-once.", step.Outcome, step.Option)
	}
	f.waitThread(t, worker.GetId(), "the builder's text after both answers", func(items []*webv1.ThreadItem) bool {
		return stageOneThreadItem(items, stageOneText("the builder is done")) != nil
	})
}

// leadWaitNotices keeps the notices of waits, without the notice of the worker's finished turn.
func leadWaitNotices(notices []*webv1.ThreadItem) []*webv1.ThreadItem {
	var waits []*webv1.ThreadItem
	for _, notice := range notices {
		if strings.Contains(notice.GetText(), "for an answer that you can give") {
			waits = append(waits, notice)
		}
	}
	return waits
}

// requireOpenRequest fails when the request is not open in the snapshot of requests.
func (f *stageOnePermissionsFixture) requireOpenRequest(t *testing.T, id string) {
	t.Helper()
	if open := f.matching(t, stageOneOpen(func(request *webv1.Request) bool { return request.GetId() == id })); len(open) != 1 {
		t.Fatal("The request is no longer open after the lead's refused answer.")
	}
}
