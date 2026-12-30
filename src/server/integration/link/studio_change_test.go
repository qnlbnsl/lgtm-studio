package linktest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The complete course of docs/demonstration.md with stand-in agents. The workflow and the profile of
// the verifier are the files of this repository, so a change of Studio that they no longer fit fails
// here. The stand-ins choose nothing: the check writes the arguments of each call. It proves the
// phases, the places and the gates, and nothing about the work of a real agent or a real candidate.
func TestStudioChangeRunsFromIssueToRelease(t *testing.T) {
	t.Parallel()
	const goal = "Repair the long phase name that the workflow diagram cuts off"
	f := newTestingFixtureWithReviewer(t, true)
	board := &partThreeCFixture{&partThreeBFixture{partThreeAFixture: &partThreeAFixture{
		sprintSevenFixture: f.sprintSevenFixture,
		work:               lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL),
	}}}
	flows := &workflowsFixture{partThreeBFixture: board.partThreeBFixture,
		flows: lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)}

	call := func(tool, name string) sprintNineAction {
		return nineCall(sprintSevenCall{Tool: tool, Result: name, ArgumentsFile: "args-" + name})
	}
	leadTurn := append(testingPropose(), call("write_end_result", "end-result"), call("plan_sprint", "plan"))
	for _, attempt := range []string{"first", "second"} {
		leadTurn = append(leadTurn,
			call("add_tasks", attempt+"-task"), call("start_worker", attempt+"-builder"),
			call("move_sprint", attempt+"-unreviewed"),
			call("start_worker", attempt+"-reviewer"), call("move_sprint", attempt+"-built"),
			call("move_sprint", attempt+"-unverified"),
			call("start_review_round", attempt+"-round"), call("add_tasks", attempt+"-check"),
			call("start_worker", attempt+"-verifier"), call("close_review_round", attempt+"-closed"),
			call("move_sprint", attempt+"-verified"))
		if attempt == "first" {
			leadTurn = append(leadTurn, call("move_sprint", "repair"))
		}
	}
	leadTurn = append(leadTurn, call("move_sprint", "lead-releases"), call("move_project", "closed-early"),
		nineWait("released"), call("move_project", "closed"))
	f.plans[goal] = [][]sprintNineAction{leadTurn}
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.scenario(id, start, again)
		if again || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
			return config
		}
		config.Turns = [][]sprintNineAction{{nineWhere("where"), call("finish_task", "finished")}}
		if strings.Contains(start.GetGoal(), "\nKind: build\n") {
			config.Turns = [][]sprintNineAction{{nineWhere("where"), call("finish_task", "untested"), testingRun("tests", nil), call("finish_task", "finished")}}
		}
		return config
	}

	// The owner approves the workflow of the base branch, and the profile with it.
	for _, name := range []string{"workflows/studio-change.json", "agents/verifier/agent.yaml", "agents/verifier/prompt.md"} {
		text, err := os.ReadFile(filepath.Join("..", "..", "..", "..", ".lgtm", name))
		if err != nil {
			t.Fatal(err)
		}
		flows.writeDefinition(t, name, string(text))
	}
	definition := f.commitSuites(t, f.suiteOf("site", map[string][]testingStep{"diagram": {{Print: "The names fit."}}}, nil))
	f.waitChoice(t)
	read := flows.readDefinitions(t)
	if len(read.GetProposed()) != 2 || len(read.GetProblems()) != 0 {
		t.Fatalf("The commit proposes %v with the problems %q, want the workflow and its profile.", read.GetProposed(), read.GetProblems())
	}
	flows.decide(t, &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW,
		Scope: webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, RepositoryId: f.repositoryID, Id: "studio-change"},
		1, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	created := flows.create(t, "studio-change", goal, true)
	project, lead := created.GetProjectId(), created.GetLeadAgentId()
	start := f.nextStart(t, lead, 0)
	leadFolder := f.where(t, start, "where").Folder
	f.approveFirst(t, start, definition)

	tell := func(startID, name string, arguments map[string]any) {
		t.Helper()
		f.writeArguments(t, startID, "args-"+name, arguments)
	}
	do := func(name string, arguments map[string]any) map[string]any {
		t.Helper()
		tell(start, name, arguments)
		return board.succeeded(t, start, name)
	}

	// Agree. The owner's agreement moves the project to Work.
	do("end-result", map[string]any{"statements": []any{
		map[string]any{"text": "At 1440 pixels the diagram shows the whole phase name."},
		map[string]any{"text": "At 1000 pixels the diagram shows the whole phase name."}}})
	if phase := board.stage(t, project).GetPhaseId(); phase != "agree" {
		t.Fatalf("The project started in %q, want agree.", phase)
	}
	if _, err := board.work.AgreeEndResult(t.Context(), partThreeBKeyed(&webv1.AgreeEndResultRequest{ProjectId: project, Revision: 1})); err != nil {
		t.Fatal(err)
	}
	if phase := board.stage(t, project).GetPhaseId(); phase != "work" {
		t.Fatalf("The agreement moved the project to %q, want work.", phase)
	}
	sprintID := partThreeAText(do("plan", map[string]any{"name": "Phase names", "goal": "Show the whole phase name.",
		"statements": []any{1, 2}}), "sprint_id")

	inPhase := func(want string) {
		t.Helper()
		if got := board.sprint(t, project, sprintID).GetPhaseId(); got != want {
			t.Fatalf("The sprint is in %q, want %s.", got, want)
		}
	}
	move := func(name, phase string) {
		t.Helper()
		do(name, map[string]any{"sprint_id": sprintID, "to_phase_id": phase})
		inPhase(phase)
	}
	refuseMove := func(name, phase string, want linkv1.ToolRefusalKind) {
		t.Helper()
		from := board.sprint(t, project, sprintID).GetPhaseId()
		tell(start, name, map[string]any{"sprint_id": sprintID, "to_phase_id": phase})
		board.refusedWith(t, start, lead, name, want, func(r *linkv1.CallToolRequest) bool {
			return r.GetMoveSprint().GetToPhaseId() == phase
		})
		inPhase(from)
	}
	checks := func(want string) {
		t.Helper()
		all := board.sprint(t, project, sprintID).GetAcceptance()
		if len(all) != 2 {
			t.Fatalf("The sprint has %d checks, want one for each statement.", len(all))
		}
		for _, check := range all {
			if check.GetState() != want {
				t.Fatalf("The website shows the check %v, want %s.", check, want)
			}
		}
	}
	const gate = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET

	seen := map[string]bool{}
	place := func(name, taskID, agent string) (string, string) {
		t.Helper()
		answer := do(name, map[string]any{"agent": agent, "task_id": taskID})
		worker, _ := answer["worker_id"].(string)
		if worker == "" && partThreeAText(answer, "queued_start_id") != "" {
			// A worker that ends still holds its place for a moment. Studio then starts this one later.
			waitFor(t, sprintSixWait, "the queued start of the place "+agent, func() bool {
				for _, started := range f.agentsWhere(sprintSevenWorkerOf(lead)) {
					if !seen[started.GetId()] {
						worker = started.GetId()
					}
				}
				return worker != ""
			})
		}
		seen[worker] = true
		return worker, f.nextStart(t, worker, 0)
	}
	previousRun := ""
	// attempt builds, reviews and merges one build task, and leaves the sprint in Verify.
	attempt := func(name, label, text string) string {
		t.Helper()
		task := partThreeATask("Whole phase name, "+name+" attempt", "build", []string{"diagram.txt"})
		// The lead and the builder count as authors of the sprint, so one vendor must build and the
		// other one verify. With this work area the builder runs on the vendor of the lead.
		task["work_area"] = "mobile_ui"
		taskID := partThreeATaskIDs(t, do(name+"-task", map[string]any{"sprint_id": sprintID, "tasks": []any{task}}))[label]
		if taskID == "" {
			t.Fatalf("The build task is not %s.", label)
		}
		builder, builderStart := place(name+"-builder", taskID, "builder")
		where := f.where(t, builderStart, "where")
		if err := os.WriteFile(filepath.Join(where.Folder, "diagram.txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		commit := sprintNineCommit(t, where.Folder, "Show the whole phase name, "+name+" attempt")
		result := map[string]any{"task_id": taskID, "outcome": "complete", "summary": "The name fits.", "commit": commit}
		// The files of this commit have no test run. In the repair, the run of the first build exists.
		tell(builderStart, "untested", result)
		board.refusedWith(t, builderStart, builder, "untested", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED,
			func(r *linkv1.CallToolRequest) bool { return r.GetFinishTask().GetCommit() == commit })
		run := f.ended(t, f.runID(t, builderStart, "tests"))
		requireRunState(t, run, poolPassed)
		if run.GetRun().GetId() == previousRun {
			t.Fatal("The repair used the test run of the first build.")
		}
		previousRun = run.GetRun().GetId()
		tell(builderStart, "finished", result)
		if state := partThreeAText(board.succeeded(t, builderStart, "finished"), "state"); state != "review" {
			t.Fatalf("The tested build entered %q, want review.", state)
		}
		refuseMove(name+"-unreviewed", "review", gate)
		review := board.reviewOf(t, project, taskID)
		_, reviewStart := place(name+"-reviewer", review.GetId(), "reviewer")
		tell(reviewStart, "finished", map[string]any{"task_id": review.GetId(), "outcome": "complete",
			"summary": passedChecks(review, "Read at "+commit+"."), "verdict": "pass", "grade": 9})
		board.succeeded(t, reviewStart, "finished")
		board.task(t, project, label, "the reviewed build task to be done", func(saved *webv1.Task) bool {
			return saved.GetState() == webv1.TaskState_TASK_STATE_DONE
		})
		sprintSevenGit(t, leadFolder, "merge", "--quiet", "--ff-only", where.Branch)
		move(name+"-built", "review")
		return commit
	}
	// verify opens a round, and the verifier starts from the merged commit.
	verify := func(name string, number uint32, commit string) (seriesID, taskID, verifierStart string) {
		t.Helper()
		round := do(name+"-round", map[string]any{"sprint_id": sprintID, "kind": "product"})
		if partThreeBNumber(round, "round") != number {
			t.Fatalf("The verification opened %v, want round %d.", round, number)
		}
		checks("verifying")
		for _, id := range partThreeATaskIDs(t, do(name+"-check", map[string]any{"sprint_id": sprintID,
			"tasks": []any{partThreeCReviewTask("candidate at " + commit)}})) {
			taskID = id
		}
		verifier, verifierStart := place(name+"-verifier", taskID, "verifier")
		if where := f.where(t, verifierStart, "where"); where.Head != commit {
			t.Fatalf("The verifier started at %s, want the merged commit %s.", where.Head, commit)
		}
		if text := flows.instructionsOf(t, verifier); !strings.Contains(text, "scripts/candidate start") {
			t.Fatal("The verifier did not get the prompt of its profile.")
		}
		return partThreeAText(round, "series_id"), taskID, verifierStart
	}

	// The first build is tested and reviewed. The verifier still refuses it.
	first := attempt("first", "1.1", "A long phase na...\n")
	refuseMove("first-unverified", "handover", gate)
	series, task, verifier := verify("first", 1, first)
	tell(verifier, "finished", map[string]any{"task_id": task, "outcome": "complete", "commit": first, "verdict": "changes", "grade": 4,
		"summary":  "The diagram cuts off the name at 1000 pixels.",
		"findings": []any{partThreeCProductFinding("E2", 200, "At 1000 pixels a person reads: A long phase na...")}})
	board.succeeded(t, verifier, "finished")
	if state := partThreeAText(do("first-closed", map[string]any{"series_id": series, "round": 1}), "state"); state != "open" {
		t.Fatalf("The refused verification left the review %q, want open.", state)
	}
	checks("repairing")
	refuseMove("first-verified", "handover", gate)
	move("repair", "build")

	// The repair needs its own test run, its own review and its own verification.
	second := attempt("second", "1.4", "A long phase name\n")
	refuseMove("second-unverified", "handover", gate)
	checks("pending")
	series, task, verifier = verify("second", 2, second)
	tell(verifier, "finished", map[string]any{"task_id": task, "outcome": "complete", "commit": second, "verdict": "pass", "grade": 9,
		"summary": board.passedProduct(t, project, sprintID, "The candidate of "+second+" shows the whole name.")})
	board.succeeded(t, verifier, "finished")
	if state := partThreeAText(do("second-closed", map[string]any{"series_id": series, "round": 2}), "state"); state != "clean" {
		t.Fatalf("The passed verification left the review %q, want clean.", state)
	}
	checks("verified")
	move("second-verified", "handover")

	// Only the owner releases, and the project cannot close before that.
	refuseMove("lead-releases", "done", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_BY_OWNER)
	tell(start, "closed-early", map[string]any{"to_phase_id": "closed"})
	board.refusedWith(t, start, lead, "closed-early", gate, func(r *linkv1.CallToolRequest) bool {
		return r.GetMoveProject().GetToPhaseId() == "closed"
	})
	if _, err := board.work.MoveSprint(t.Context(), partThreeBKeyed(&webv1.MoveSprintRequest{SprintId: sprintID, ToPhaseId: "done"})); err != nil {
		t.Fatalf("The owner could not release the verified change: %v", err)
	}
	inPhase("done")
	checks("verified")
	f.release(t, start, "released")
	do("closed", map[string]any{"to_phase_id": "closed"})
	if phase := board.stage(t, project).GetPhaseId(); phase != "closed" {
		t.Fatalf("The project is in %q, want closed.", phase)
	}
	builds := 0
	for _, saved := range board.tasks(t, project) {
		if saved.GetKind() == webv1.TaskKind_TASK_KIND_BUILD {
			builds++
		}
	}
	if builds != 2 {
		t.Fatalf("The project has %d build tasks, want the change and one repair.", builds)
	}
}
