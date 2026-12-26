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

// A run keeps the role texts with which it began. The owner edits the builder and the lead after the
// first sprint was planned. The builders of both sprints, a builder after a resume, and the resumed
// lead keep the first text. The next project takes the edit. The owner's lower level for workers
// applies to the open run at once.
func TestRunKeepsItsRoleTexts(t *testing.T) {
	t.Parallel()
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
	const auto, edit, readOnly = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING,
		webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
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
		if openingGoal(start_) != goal || start_.GetResumeSessionId() != "" {
			return nil
		}
		return [][]sprintSevenAction{{
			sevenWait("agreed"), partThreeANoScreenChanges(), plan("first"),
			sevenWait("edited"), plan("second"), add("first"), add("second"), start("first-builder"), start("second-builder"),
			sevenWait("lowered"), start("first-limited"), start("second-limited"),
			sevenWait("read-only"), start("first-refused"),
			sevenText("the lead started its builders"),
		}}
	})
	repository, _ := m.addRepository(t, nil)
	project, leadID := m.createProject(t, repository, goal, "claude")
	leadStart, _ := m.latestStart(t, leadID, 0)
	if _, err := work.AgreeEndResult(t.Context(), keyed(&webv1.AgreeEndResultRequest{ProjectId: project})); err != nil {
		t.Fatalf("AgreeEndResult failed (%s: %v).", connect.CodeOf(err), err)
	}
	m.release(t, leadStart, "agreed")
	m.requireCall(t, leadStart, "first")
	save(builder, "Builder text two.")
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
		for _, title := range []string{name + "-builder", name + "-limited", name + "-refused"} {
			specs = append(specs, partThreeATask(title, "other", []string{title + ".go"}))
		}
		write("add-"+name, map[string]any{"sprint_id": sprint(name), "tasks": specs})
		m.requireCall(t, leadStart, "added-"+name)
	}
	assign := func(name string) {
		t.Helper()
		write(name, partThreeAStartOnTask(scalar[string](t, db, "SELECT id FROM tasks WHERE title = $1", name)))
	}
	worker := func(name string) string {
		t.Helper()
		m.requireCall(t, leadStart, "started-"+name)
		return scalar[string](t, db, "SELECT holder_agent_id FROM tasks WHERE title = $1", name)
	}
	m.release(t, leadStart, "edited")
	m.requireCall(t, leadStart, "second")
	tasks("first")
	tasks("second")
	assign("first-builder")
	assign("second-builder")
	check := func(what, startID, want string) {
		t.Helper()
		if prompt := m.opening(t, startID).SystemPrompt; !strings.Contains(prompt, want) {
			t.Errorf("%s does not have %q.", what, want)
		}
	}
	first, second := worker("first-builder"), worker("second-builder")
	firstStart, command := m.latestStart(t, first, 0)
	check("The new builder of the first sprint", firstStart, "Builder text one.")
	if got := webv1.PermissionLevel(command.GetPermissionLevel()); got != auto {
		t.Errorf("The builder started at %s, want %s.", got, auto)
	}
	secondStart, _ := m.latestStart(t, second, 0)
	check("The builder of the second sprint", secondStart, "Builder text one.")
	f.idle(t, first, "the first builder")
	f.idle(t, second, "the second builder")
	check("The resumed builder of the first sprint", f.restartAgent(t, first), "Builder text one.")
	f.idle(t, first, "the resumed builder")

	level(edit)
	assign("first-limited")
	assign("second-limited")
	m.release(t, leadStart, "lowered")
	for name, text := range map[string]string{"first-limited": "Builder text one.", "second-limited": "Builder text one."} {
		startID, command := m.latestStart(t, worker(name), 0)
		check(name, startID, text)
		if got := webv1.PermissionLevel(command.GetPermissionLevel()); got != edit {
			t.Errorf("%s started at %s after the owner lowered the level, want %s.", name, got, edit)
		}
	}
	// A read-only worker cannot do a task that edits a file. The lead hears which one, and no worker
	// starts.
	before := m.startCount()
	level(readOnly)
	assign("first-refused")
	m.release(t, leadStart, "read-only")
	m.waitMarker(t, leadStart, "started-first-refused")
	if data, err := os.ReadFile(m.marker(leadStart, "started-first-refused")); err != nil || !strings.Contains(string(data), "edits first-refused.go") {
		t.Errorf("The start of a read-only worker for an edit returned %s (%v).", data, err)
	}
	if scalar[bool](t, db, "SELECT holder_agent_id IS NOT NULL FROM tasks WHERE title = 'first-refused'") || m.startCount() != before {
		t.Error("A read-only worker started for a task that edits a file.")
	}
	level(auto)
	f.idle(t, leadID, "the lead")
	check("The resumed lead", f.restartAgent(t, leadID), "Lead text one.")
	f.idle(t, leadID, "the resumed lead")
	execute(t, db, "UPDATE sprints SET phase_id = 'done', lane = 4 WHERE id = $1", sprint("first"))
	check("The lead after the first sprint", f.restartAgent(t, leadID), "Lead text one.")

	_, nextLead := m.createProject(t, repository, "The next goal.", "claude")
	nextStart, _ := m.latestStart(t, nextLead, 0)
	check("The lead of the next project", nextStart, "Lead text two.")
}
