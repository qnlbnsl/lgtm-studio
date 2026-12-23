package linktest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The worker starts without a task while two sprints have different builder instructions.
// Whichever path gives it a task must respect the sprint whose task it takes.
func TestReviewAssignmentAcrossSprints(t *testing.T) {
	for _, mode := range []string{"assign", "claim", "same"} {
		t.Run(mode, func(t *testing.T) { testReviewWorker(t, mode) })
	}
}
func testReviewWorker(t *testing.T, mode string) {
	const goal = "kept role goal"
	f := newFilesFixture(t, false)
	m := f.m
	db := openObserver(t, f.server)
	http := copyProjectHTTPClient(f.server.HTTPClient)
	work := lgtmv1connect.NewWorkServiceClient(http, f.server.URL)
	requests := lgtmv1connect.NewRequestServiceClient(http, f.server.URL)
	save := func(role webv1.AgentRole, text string) {
		t.Helper()
		if _, err := f.files.SaveRoleText(t.Context(), keyed(&webv1.SaveRoleTextRequest{Role: role, Text: new(text)})); err != nil {
			t.Fatalf("SaveRoleText failed (%s: %v).", connect.CodeOf(err), err)
		}
	}
	level := func(worker webv1.PermissionLevel) {
		t.Helper()
		if _, err := requests.SetPermissionSettings(t.Context(), keyed(&webv1.SetPermissionSettingsRequest{Settings: &webv1.PermissionSettings{
			LeadLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, WorkerLevel: worker}})); err != nil {
			t.Fatalf("SetPermissionSettings failed (%s: %v).", connect.CodeOf(err), err)
		}
	}
	const builder, lead = webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD
	const auto = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	save(builder, "Builder text one.")
	save(lead, "Lead text one.")
	level(auto)
	plan := func(name string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: name, Arguments: map[string]any{"name": name, "goal": "Index the " + name + " reports."}})
	}
	add := func(name string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added-" + name, ArgumentsFile: "add-" + name})
	}
	start := func(name string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started-" + name, ArgumentsFile: name})
	}
	m.setPlan(func(_ string, start_ *linkv1.StartAgent) [][]sprintSevenAction {
		if openingGoal(start_) != goal && mode == "claim" && start_.GetResumeSessionId() == "" {
			return [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "claim_task", Result: "claimed", Arguments: map[string]any{}}), sevenText("checked")}}
		}
		if openingGoal(start_) != goal || start_.GetResumeSessionId() != "" {
			return nil
		}
		actions := []sprintSevenAction{
			sevenWait("agreed"), partThreeANoScreenChanges(), plan("first"),
			sevenWait("edited"), plan("second"), add("second"), start("free"),
		}
		if mode != "claim" {
			actions = append(actions, sevenCall(sprintSevenCall{Tool: "assign_task", Result: "assigned", ArgumentsFile: "target"}))
		}
		return [][]sprintSevenAction{append(actions, sevenText("lead finished"))}
	})
	repository, _ := m.addRepository(t, nil)
	project, leadID := m.createProject(t, repository, goal, "claude")
	leadStart, _ := m.latestStart(t, leadID, 0)
	if _, err := work.AgreeEndResult(t.Context(), keyed(&webv1.AgreeEndResultRequest{ProjectId: project})); err != nil {
		t.Fatalf("AgreeEndResult failed (%s: %v).", connect.CodeOf(err), err)
	}
	m.release(t, leadStart, "agreed")
	m.requireCall(t, leadStart, "first")
	if mode != "same" {
		save(builder, "Builder text two.")
	}
	save(lead, "Lead text two.")
	sprint := func(name string) string {
		return scalar[string](t, db, "SELECT id FROM sprints WHERE project_id = $1 AND name = $2", project, name)
	}
	write := func(name string, arguments map[string]any) {
		t.Helper()
		body, err := json.Marshal(arguments)
		if err != nil || writeLifecycleFile(m.marker(leadStart, name), body) != nil {
			t.Fatal("Could not write the arguments of a tool call.")
		}
	}
	tasks := func(name string) {
		t.Helper()
		specs := []any{}
		for _, title := range []string{name + "-builder"} {
			specs = append(specs, partThreeATask(title, "other", []string{title + ".go"}))
		}
		write("add-"+name, map[string]any{"sprint_id": sprint(name), "tasks": specs})
		m.requireCall(t, leadStart, "added-"+name)
	}
	m.release(t, leadStart, "edited")
	m.requireCall(t, leadStart, "second")

	tasks("second")

	write("free", modelPolicyWorkerArguments("builder", "Wait for the task from the lead."))
	m.requireCall(t, leadStart, "started-free")
	free := scalar[string](t, db, "SELECT id FROM agents WHERE project_id=$1 AND role='builder'", project)
	firstStart, _ := m.latestStart(t, free, 0)
	f.idle(t, free, "builder without a task")
	target := scalar[string](t, db, "SELECT id FROM tasks WHERE title='second-builder'")
	startID, marker := firstStart, "claimed"
	if mode != "claim" {
		write("target", map[string]any{"task_id": target, "worker_id": free})
		startID, marker = leadStart, "assigned"
	}
	m.waitMarker(t, startID, marker)
	data, err := os.ReadFile(m.marker(startID, marker))
	if err != nil {
		t.Fatal(err)
	}
	held := scalar[bool](t, db, "SELECT coalesce(holder_agent_id,'')=$2 FROM tasks WHERE id=$1", target, free)
	if mode == "same" {
		if active, _ := m.latestStart(t, free, 0); !held || active != firstStart {
			t.Fatalf("A worker with matching instructions did not keep its start and take the task: %.240s", data)
		}
		return
	}
	if !held {
		if !strings.Contains(string(data), "Sprint 2 keeps other instructions for this role") {
			t.Fatalf("The task was not given for another reason: %.240s", data)
		}
		return
	}
	active, _ := m.latestStart(t, free, 0)
	prompt := m.opening(t, active).SystemPrompt
	if strings.Contains(prompt, "Builder text one.") && !strings.Contains(prompt, "Builder text two.") {
		t.Fatalf("The worker holds the second sprint's task under the first sprint's role text. Same start: %v", firstStart == active)
	}
	if !strings.Contains(prompt, "Builder text two.") {
		t.Fatal("No second sprint role text.")
	}
}
