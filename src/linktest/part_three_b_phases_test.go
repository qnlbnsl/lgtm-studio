package linktest

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks LB1 and LB2 of sprint B: the gates of the moves of a sprint, the owner's override, a
// fix sprint, and the steps of a phase that reach the lead from the sprint's copy of its workflow.
//
// The project turns off agent review so finishing the task satisfies the gate.
// The case starts a server, a runner, a lead and a builder,
// so it takes longer than 20 seconds on a loaded host; it waits for no limit of the product.
func TestPartThreeBPhases(t *testing.T) {
	t.Parallel()
	const ownSteps = "Build the printer by the owner's own steps."
	f := newPartThreeBFixture(t)
	move := func(result, arguments string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "move_sprint", Result: result, ArgumentsFile: arguments})
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan-fix", Arguments: map[string]any{
					"name": "Hotfix", "goal": "Stop the crash.", "fix": true, "fix_reason": "The parser crashes on empty input."}}),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan-printer", Arguments: map[string]any{
					"name": "Printer", "goal": "Print the language."}}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added", ArgumentsFile: "tasks"}),
				move("built", "to-build"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", ArgumentsFile: "start-a"}),
				move("early", "early-verify"),
				move("verified", "to-verify"),
				move("reviewed", "to-review"),
				move("handed", "to-handover"),
				move("not-done", "to-done"),
				move("fix-built", "fix-build"),
				move("fix-verified", "fix-verify"),
				move("fix-reviewed", "fix-review"),
				move("fix-handed", "fix-handover"),
				move("fix-done", "fix-to-done"),
				move("printer-built", "printer-build"),
				sevenText("the lead moved its sprints"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}),
				sevenText("the builder finished its task"),
			}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three b phases goal")
	// A new project merges a fix sprint on its own after a passing full run (sprint B of the rest of
	// the website), and refuses the move to Done without one. This check is of the gates of stage 1,
	// so the project turns the automatic merge off; TestStageTwoRestBProjectWorkflow checks the merge.
	if _, err := f.projects.SetProjectSettings(t.Context(), s1RepoKeyed(&webv1.SetProjectSettingsRequest{
		ProjectId: project, Settings: &webv1.ProjectSettings{AutoMergeFix: false, NightlyFullRun: false, AgentReview: new(bool)},
	})); err != nil {
		t.Fatalf("Could not turn off the automatic merge of fix sprints: %v.", err)
	}
	f.agree(t, project, leadStart)
	parser := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	fix := partThreeAText(f.succeeded(t, leadStart, "plan-fix"), "sprint_id")
	printer := partThreeAText(f.succeeded(t, leadStart, "plan-printer"), "sprint_id")
	if parser == "" || fix == "" || printer == "" {
		t.Fatal("plan_sprint did not return the identifiers of the three sprints.")
	}
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": parser, "tasks": []any{
		partThreeATask("Lexer", "other", []string{"lexer.go"})}})
	lexer := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))["1.1"]
	movesTo := func(name, sprintID, phase string, extra map[string]any) {
		arguments := map[string]any{"sprint_id": sprintID, "to_phase_id": phase}
		for key, value := range extra {
			arguments[key] = value
		}
		f.writeArguments(t, leadStart, name, arguments)
	}
	moved := func(name, phase string) {
		t.Helper()
		if got := partThreeAText(f.succeeded(t, leadStart, name), "phase_id"); got != phase {
			t.Fatalf("move_sprint %s returned the phase %q, want %s.", name, got, phase)
		}
	}
	gateNotMet := func(name string) {
		t.Helper()
		f.refusedWith(t, leadStart, lead, name, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
			func(request *linkv1.CallToolRequest) bool { return request.GetMoveSprint() != nil })
	}

	// LB2. Sprint 1 enters 4 Build, and the lead receives the steps of 4 Build from the sprint's
	// copy of the shipped build loop.
	buildSteps := f.shippedSteps(t, project, "build")
	movesTo("to-build", parser, "build", nil)
	moved("built", "build")
	f.noticeWith(t, lead, lead, "the steps of 4 Build for sprint 1", "Sprint 1, Parser, entered 4 Build.", buildSteps)

	// LB1. The lead's move from 4 Build to 5 Verify is refused while the builder holds task 1.1.
	f.writeArguments(t, leadStart, "start-a", partThreeAStartOnTask(lexer))
	builder := partThreeAText(f.succeeded(t, leadStart, "started"), "worker_id")
	f.task(t, project, "1.1", "task 1.1 held by the builder", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == builder
	})
	movesTo("early-verify", parser, "verify", nil)
	gateNotMet("early")

	// LB1. Once task 1.1 is done, the move is allowed, and so are the moves to 6 Review and 7 Hand
	// over. The lead's move from 7 Hand over to Done is refused for a sprint that is not a fix.
	builderStart, _ := f.startAgentOf(t, builder)
	f.writeArguments(t, builderStart, "finish", map[string]any{"task_id": lexer, "outcome": "complete", "summary": "The lexer works."})
	if state := partThreeAText(f.succeeded(t, builderStart, "finished"), "state"); state != "done" {
		t.Fatalf("finish_task of the task of the kind other returned the state %q, want done.", state)
	}
	movesTo("to-verify", parser, "verify", nil)
	moved("verified", "verify")
	movesTo("to-review", parser, "review", nil)
	moved("reviewed", "review")
	movesTo("to-handover", parser, "handover", nil)
	moved("handed", "handover")
	movesTo("to-done", parser, "done", nil)
	gateNotMet("not-done")
	if sprint := f.sprint(t, project, parser); sprint.GetPhaseId() != "handover" ||
		!slices.ContainsFunc(sprint.GetNextMoves(), func(gate *webv1.GateState) bool {
			return gate.GetToPhaseId() == "done" && gate.GetBy() == webv1.MoveActor_MOVE_ACTOR_LEAD &&
				gate.GetGate() == "fix_users_cannot_see" && !gate.GetMet()
		}) {
		t.Fatal("WatchSprints did not show sprint 1 in 7 Hand over with the lead's move to Done unmet.")
	}

	// LB1. The fix sprint goes through its phases, and the lead moves it from 7 Hand over to Done
	// with its statement that no person using the product would notice the change.
	movesTo("fix-build", fix, "build", nil)
	movesTo("fix-verify", fix, "verify", nil)
	movesTo("fix-review", fix, "review", nil)
	movesTo("fix-handover", fix, "handover", nil)
	movesTo("fix-to-done", fix, "done", map[string]any{"users_cannot_see": true})
	moved("fix-built", "build")
	moved("fix-verified", "verify")
	moved("fix-reviewed", "review")
	moved("fix-handed", "handover")
	moved("fix-done", "done")
	if sprint := f.sprint(t, project, fix); sprint.GetPhaseId() != "done" || sprint.GetLane() != webv1.SprintLane_SPRINT_LANE_DONE ||
		!sprint.GetFix() || sprint.GetFixReason() != "The parser crashes on empty input." {
		t.Fatal("WatchSprints did not show the fix sprint done, with its mark and its reason.")
	}

	// LB2. Sprint 3 keeps a copy of a workflow whose build steps differ, as a sprint planned under
	// the owner's server file does. The lead receives those steps when it enters 4 Build, while
	// sprint 1 received the shipped steps above.
	f.keepChangedCopy(t, printer, func(workflow map[string]any) { partThreeBSetSteps(t, workflow, "build", ownSteps) })
	movesTo("printer-build", printer, "build", nil)
	moved("printer-built", "build")
	steps := f.noticeWith(t, lead, lead, "the steps of 4 Build for sprint 3", "Sprint 3, Printer, entered 4 Build.", ownSteps)
	if strings.Contains(steps.GetText(), buildSteps) {
		t.Fatal("The lead's message for sprint 3 holds the shipped build steps, not the steps of the sprint's own copy.")
	}

	// LB1. The owner's move of sprint 3 past its unmet gate is refused without override_gate, and
	// allowed with it. The sprint's output records the override, and the lead hears of it.
	add := &webv1.AddTaskRequest{SprintId: printer, Task: &webv1.TaskSpec{Title: "Layout", Brief: "Lay the output out.",
		Kind: webv1.TaskKind_TASK_KIND_OTHER, Complexity: webv1.WorkerComplexity_WORKER_COMPLEXITY_LOW,
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "Format one output stream."}}
	if _, err := f.work.AddTask(t.Context(), partThreeBKeyed(add)); err != nil {
		t.Fatalf("The owner could not add a task to sprint 3 (%s).", connect.CodeOf(err))
	}
	if sprint := f.sprint(t, project, printer); !slices.ContainsFunc(sprint.GetNextMoves(), func(gate *webv1.GateState) bool {
		return gate.GetToPhaseId() == "verify" && gate.GetGate() == "tasks_done" && !gate.GetMet() && gate.GetSentence() != ""
	}) {
		t.Fatal("WatchSprints did not show the move of sprint 3 to 5 Verify with its unmet gate and the server's sentence.")
	}
	_, err := f.work.MoveSprint(t.Context(), partThreeBKeyed(&webv1.MoveSprintRequest{SprintId: printer, ToPhaseId: "verify"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The owner's move past an unmet gate without override_gate returned %s, want failed_precondition.", connect.CodeOf(err))
	}
	if _, err := f.work.MoveSprint(t.Context(), partThreeBKeyed(&webv1.MoveSprintRequest{SprintId: printer, ToPhaseId: "verify",
		OverrideGate: true})); err != nil {
		t.Fatalf("The owner's move past an unmet gate with override_gate was refused (%s).", connect.CodeOf(err))
	}
	if sprint := f.sprint(t, project, printer); sprint.GetPhaseId() != "verify" ||
		!slices.ContainsFunc(sprint.GetOutputs(), func(out *webv1.PhaseOutput) bool {
			return out.GetGateOverridden() && out.GetByOwner()
		}) {
		t.Fatal("WatchSprints did not show sprint 3 in 5 Verify with an output that records the owner's override.")
	}
	f.noticeWith(t, lead, lead, "the lead's message about the owner's override", "The owner moved sprint 3, Printer",
		"The owner moved past a gate that was not met")
}
