package linktest

import (
	"os"
	"path/filepath"
	"slices"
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
//
// The lead and the builder count as authors of the sprint. They run on two vendors here, so no third
// vendor is left for the verifier, and the owner allows each of its starts.
func TestStudioChangeRunsFromIssueToRelease(t *testing.T) {
	t.Parallel()
	playStudioChange(t, false)
}

// The owner starts the lead on the default of its harness, so it has no assigned model and may not
// open the verification. It hands the sprint to the place sprint-lead, which leads it through the
// repair to Release and hands the verified commit back. Its vendor and the builder's are the same, so
// the other vendor verifies without a permission of the owner. Ordinary workers run at a lower level
// here than the verifier needs.
func TestStudioChangeWithALeadOnItsHarnessDefault(t *testing.T) {
	t.Parallel()
	playStudioChange(t, true)
}

func playStudioChange(t *testing.T, harnessDefault bool) {
	t.Helper()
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
	building := func(attempt string) []sprintNineAction {
		return []sprintNineAction{call("add_tasks", attempt+"-task"), call("start_worker", attempt+"-builder"),
			call("move_sprint", attempt+"-unreviewed"), call("start_worker", attempt+"-reviewer"), call("move_sprint", attempt+"-built"),
			call("move_sprint", attempt+"-unverified")}
	}
	verifying := func(attempt string) []sprintNineAction {
		turn := []sprintNineAction{call("start_review_round", attempt+"-round"), call("add_tasks", attempt+"-check")}
		if !harnessDefault {
			turn = append(turn, call("start_worker", attempt+"-no-vendor"), call("ask_owner", attempt+"-asked"))
		}
		return append(turn, call("start_worker", attempt+"-verifier"), call("close_review_round", attempt+"-closed"),
			call("move_sprint", attempt+"-verified"))
	}
	fromVerify := slices.Concat(verifying("first"), []sprintNineAction{call("move_sprint", "repair")}, building("second"), verifying("second"))
	sprintLeadTurn := slices.Concat([]sprintNineAction{nineWhere("where")}, fromVerify, []sprintNineAction{call("post", "handoff")})
	leadTurn := slices.Concat(testingPropose(), []sprintNineAction{call("write_end_result", "end-result"), call("plan_sprint", "plan")}, building("first"))
	if harnessDefault {
		leadTurn = append(leadTurn, call("start_review_round", "no-model"), call("start_worker", "sprint-lead"))
	} else {
		leadTurn = append(leadTurn, fromVerify...)
	}
	releasing := []sprintNineAction{call("move_sprint", "lead-releases"), call("move_project", "closed-early"),
		nineWait("released"), call("move_project", "closed")}
	f.plans[goal] = [][]sprintNineAction{append(leadTurn, releasing...)}
	if harnessDefault {
		// The project's lead ends its turn after the handover of the sprint, so a message must wake it.
		f.plans[goal] = [][]sprintNineAction{leadTurn, append([]sprintNineAction{call("read_posts", "handoff-read")}, releasing...)}
	}
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.scenario(id, start, again)
		if start.GetTeamLead() && !again {
			config.Turns = [][]sprintNineAction{sprintLeadTurn}
			return config
		}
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
	// A machine with fewer places queues a start until an earlier worker has ended.
	if _, err := f.page.SetRunnerAgentLimit(t.Context(), partThreeBKeyed(&webv1.SetRunnerAgentLimitRequest{Id: f.id, Limit: 8})); err != nil {
		t.Fatal(err)
	}
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	builderLevel := linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	if harnessDefault {
		builderLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
		if _, err := requests.SetPermissionSettings(t.Context(), partThreeBKeyed(&webv1.SetPermissionSettingsRequest{Settings: &webv1.PermissionSettings{
			LeadLevel:   webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			WorkerLevel: webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING}})); err != nil {
			t.Fatal(err)
		}
	}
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
	projectLead, projectStart, projectFolder := lead, start, leadFolder
	f.approveFirst(t, start, definition)
	if harnessDefault {
		// Only an account whose login downloads its agent offers this choice of a lead. The fixture has
		// none, so it records the state of such a lead: the owner's choice, and no model assignment.
		for _, change := range []string{"DELETE FROM model_policy_assignments WHERE agent_id = $1",
			"DELETE FROM model_policy_agent_selections WHERE agent_id = $1",
			"UPDATE agents SET owner_harness_default = true WHERE id = $1"} {
			if _, err := f.db.Exec(t.Context(), change, lead); err != nil {
				t.Fatal(err)
			}
		}
	}

	tell := func(startID, name string, arguments map[string]any) {
		t.Helper()
		f.writeArguments(t, startID, "args-"+name, arguments)
	}
	// The sprint's lead makes these calls. It is the project's lead until another agent leads the sprint.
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
	place := func(name string, arguments map[string]any) (string, string) {
		t.Helper()
		answer := do(name, arguments)
		worker, _ := answer["worker_id"].(string)
		if worker == "" && partThreeAText(answer, "queued_start_id") != "" {
			// A worker that ends still holds its place for a moment. Studio then starts this one later.
			waitFor(t, sprintSixWait, "the queued start "+name, func() bool {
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
		if harnessDefault {
			task["work_area"] = "mobile_ui"
		}
		taskID := partThreeATaskIDs(t, do(name+"-task", map[string]any{"sprint_id": sprintID, "tasks": []any{task}}))[label]
		if taskID == "" {
			t.Fatalf("The build task is not %s.", label)
		}
		builder, builderStart := place(name+"-builder", map[string]any{"agent": "builder", "task_id": taskID})
		if level := f.command(builderStart).GetPermissionLevel(); level != builderLevel {
			t.Fatalf("The builder started at %s, want %s.", level, builderLevel)
		}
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
		_, reviewStart := place(name+"-reviewer", map[string]any{"agent": "reviewer", "task_id": review.GetId()})
		if level := f.command(reviewStart).GetPermissionLevel(); level != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			t.Fatalf("The reviewer started at %s, want read-only.", level)
		}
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
	var grants []string
	// verify opens a round, lets the verifier start from the merged commit and finish with the result,
	// and closes the round, which must leave the review in the state.
	verify := func(name string, number uint32, commit string, result map[string]any, state string) {
		t.Helper()
		round := do(name+"-round", map[string]any{"sprint_id": sprintID, "kind": "product"})
		if partThreeBNumber(round, "round") != number {
			t.Fatalf("The verification opened %v, want round %d.", round, number)
		}
		checks("verifying")
		var taskID string
		for _, id := range partThreeATaskIDs(t, do(name+"-check", map[string]any{"sprint_id": sprintID,
			"tasks": []any{partThreeCReviewTask("candidate at " + commit)}})) {
			taskID = id
		}
		starting := map[string]any{"agent": "verifier", "task_id": taskID, "permission_level": "automatic_review"}
		if !harnessDefault {
			// The permission of the first verification does not cover the second one.
			if len(grants) > 0 {
				starting["user_model_grant_id"] = grants[0]
			}
			tell(start, name+"-no-vendor", starting)
			if record := board.called(t, start, name+"-no-vendor"); !record.refused() {
				t.Fatalf("A verifier of an author's vendor started without a permission: %s", record.text())
			}
			request := partThreeAText(do(name+"-asked", map[string]any{"question": "May the author's vendor verify the change?",
				"task_id": taskID, "same_vendor_review": true}), "request_id")
			if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: request, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}); err != nil {
				t.Fatalf("The owner could not allow the verifier: %v", err)
			}
			f.waitThread(t, lead, "the owner's permission", func(items []*webv1.ThreadItem) bool {
				for _, item := range items {
					_, grant, found := strings.Cut(item.GetText(), `user_model_grant_id "`)
					if grant, _, _ = strings.Cut(grant, `"`); found && !slices.Contains(grants, grant) {
						grants = append(grants, grant)
						return true
					}
				}
				return false
			})
			starting["user_model_grant_id"] = grants[len(grants)-1]
		}
		verifier, verifierStart := place(name+"-verifier", starting)
		if where := f.where(t, verifierStart, "where"); where.Head != commit {
			t.Fatalf("The verifier started at %s, want the merged commit %s.", where.Head, commit)
		}
		if text := flows.instructionsOf(t, verifier); !strings.Contains(text, "scripts/candidate start") {
			t.Fatal("The verifier did not get the prompt of its profile.")
		}
		// It installs packages and builds a candidate, which the read-only level refuses.
		if level := f.command(verifierStart).GetPermissionLevel(); level != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
			t.Fatalf("The verifier started at %s, want automatic review.", level)
		}
		result["task_id"], result["outcome"], result["commit"] = taskID, "complete", commit
		tell(verifierStart, "finished", result)
		board.succeeded(t, verifierStart, "finished")
		closed := do(name+"-closed", map[string]any{"series_id": partThreeAText(round, "series_id"), "round": number})
		if got := partThreeAText(closed, "state"); got != state {
			t.Fatalf("Verification %d left the review %q, want %s.", number, got, state)
		}
	}

	// The first build is tested and reviewed. The verifier still refuses it.
	first := attempt("first", "1.1", "A long phase na...\n")
	refuseMove("first-unverified", "handover", gate)
	if harnessDefault {
		tell(start, "no-model", map[string]any{"sprint_id": sprintID, "kind": "product"})
		if record := board.called(t, start, "no-model"); !record.refused() || !strings.Contains(record.text(), "Start a team lead") {
			t.Fatalf("The round of a lead without an assigned model was answered with %q.", record.text())
		}
		lead, start = place("sprint-lead", map[string]any{"agent": "sprint-lead", "sprint_id": sprintID,
			"permission_level": "automatic_review", "task": "Lead the sprint from Verify to Release."})
		if level := f.command(start).GetPermissionLevel(); level != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
			t.Fatalf("The sprint lead started at %s, want automatic review.", level)
		}
		leadFolder = f.where(t, start, "where").Folder
	}
	verify("first", 1, first, map[string]any{"verdict": "changes", "grade": 4,
		"summary":  "The diagram cuts off the name at 1000 pixels.",
		"findings": []any{partThreeCProductFinding("E2", 200, "At 1000 pixels a person reads: A long phase na...")}}, "open")
	checks("repairing")
	refuseMove("first-verified", "handover", gate)
	move("repair", "build")

	// The repair needs its own test run, its own review and its own verification.
	second := attempt("second", "1.4", "A long phase name\n")
	refuseMove("second-unverified", "handover", gate)
	checks("pending")
	verify("second", 2, second, map[string]any{"verdict": "pass", "grade": 9,
		"summary": board.passedProduct(t, project, sprintID, "The candidate of "+second+" shows the whole name.")}, "clean")
	checks("verified")
	move("second-verified", "handover")

	if harnessDefault {
		// Studio gives the steps of Release to the sprint lead alone. Its post holds the verified commit
		// for the project's lead. A post does not wake a lead without an assignment (issue 2864), so the
		// owner writes to it, and it reads the post before it merges the commit.
		receives := func(agent, what, text string) {
			t.Helper()
			f.waitThread(t, agent, what, func(items []*webv1.ThreadItem) bool {
				return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool { return strings.Contains(item.GetText(), text) })
			})
		}
		receives(lead, "the steps of Release at the sprint lead", "hand the change to the project lead with one post")
		if head := sprintSevenGit(t, projectFolder, "rev-parse", "HEAD"); head != first {
			t.Fatalf("The project's branch is at %s before the handoff, want the first build %s.", head, first)
		}
		request := "Verified commit " + second + ". Merge it into your branch with a fast-forward, and then tell the owner."
		const wake = "The handoff of the sprint lead waits for you."
		do("handoff", map[string]any{"to_lead": true, "kind": "handoff", "action_required": true, "text": request})
		if _, err := f.sprintSixFixture.agents.SendMessage(t.Context(), partThreeBKeyed(&webv1.SendMessageRequest{AgentId: projectLead, Text: wake})); err != nil {
			t.Fatal(err)
		}
		receives(projectLead, "the owner's message at the project's lead", wake)
		tell(projectStart, "handoff-read", map[string]any{})
		if !partThreeAPostsHold(t, board.succeeded(t, projectStart, "handoff-read"), request) {
			t.Fatal("The project's lead cannot read the handoff with the verified commit.")
		}
		sprintSevenGit(t, projectFolder, "merge", "--quiet", "--ff-only", second)
		lead, start = projectLead, projectStart
	}
	if head := sprintSevenGit(t, projectFolder, "rev-parse", "HEAD"); head != second {
		t.Fatalf("The project's branch is at %s, want the verified commit %s.", head, second)
	}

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
