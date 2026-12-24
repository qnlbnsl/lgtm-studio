package linktest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A real closed review round and real finished tasks each start the mapped
// workflow once, through the paired server, runner and pinned act.
func TestStudioTaskAndReviewEvents(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	const file = ".github/workflows/studio.yml"
	const body = `name: Studio
on: pull_request
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: echo "ran ${{ github.event_name }} ${{ github.event.action }} on $(git log -1 --format=%s)"
`
	source := s1RepoWriteCommit(t, f.checkout, file, body)
	if err := os.MkdirAll(filepath.Join(f.checkout, ".lgtm"), 0o755); err != nil {
		t.Fatal(err)
	}
	s1RepoWriteCommit(t, f.checkout, ".lgtm/studio.json", fmt.Sprintf(`{"version":1,"source":"%s","summary":"Fixture","actionTriggers":[
 {"event":"studio:task_completed","workflow":"%s"},{"event":"studio:review_finished","workflow":"%s"}]}`, source, file, file))
	scan := func() *web.RepositorySetupResponse {
		return restARPC(t, "scan the setup", f.files.RepositorySetup, &web.RepositorySetupRequest{Checkout: f.main})
	}
	update := func(action string, items ...*web.StudioActionTrigger) {
		t.Helper()
		inv := scan().Inventory
		if _, err := f.files.RepositorySetup(t.Context(), s1RepoKeyed(&web.RepositorySetupRequest{
			Checkout: f.main, Head: inv.Head, ExpectedBranch: &inv.Branch, Action: action, ActionTriggers: items})); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	update("restore")
	f.approveWorkflow(t, "", f.repositoryID, file)
	for _, mapping := range scan().Inventory.ActionTriggers {
		update("approve_trigger", mapping)
	}
	// The main branch moves on after the owner approved the mappings.
	later := s1RepoWriteCommit(t, f.checkout, "later.txt", "later")

	call := func(tool, result string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: tool, Result: result, ArgumentsFile: result + "-args"})
	}
	f.setPlan(func(n int, id string, _ *link.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed), partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{"name": "Parser", "goal": "Parse the language."}}),
				call("start_review_round", "p1"), call("add_tasks", "p1-added"), call("start_worker", "p1-worker"), call("close_review_round", "p1-closed"),
				call("add_tasks", "added"), call("start_worker", "builder"), call("start_worker", "reviewer"), sevenText("done"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{call("finish_task", "p1-pass"), sevenText("plan reviewed")}}
		case 2:
			config.Turns = [][]sprintSevenAction{{call("finish_task", "built"), sevenText("built")}}
		case 3:
			config.Turns = [][]sprintSevenAction{{call("finish_task", "passed"), sevenText("reviewed")}}
		}
		return config
	})
	runs := f.watchRuns(t, &web.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	seen := map[string]bool{}
	next := func(what string) (event, commit string) {
		t.Helper()
		run := runs.wait(t, what, func(r *web.ActionRun) bool { return r.Path == file && !seen[r.Id] })
		seen[run.Id] = true
		end := runs.ended(t, run.Id)
		if end.State != web.RunState_RUN_STATE_PASSED {
			t.Fatalf("%s: %v", what, end)
		}
		log := f.stepLog(t, run.Id, 0, 1)
		t.Logf("%s: commit %s, %s", what, end.Commit, strings.TrimSpace(log))
		for _, name := range []string{"studio:task_completed", "studio:review_finished"} {
			if strings.Contains(log, "ran repository_dispatch "+name) {
				event = name
			}
		}
		return event, end.Commit
	}

	project, _, lead := f.project(t, "Build the parser.", web.ProjectKind_PROJECT_KIND_UNSPECIFIED, nil)
	f.work.agree(t, project, lead)
	sprint := partThreeAText(f.work.succeeded(t, lead, "plan"), "sprint_id")
	f.work.withoutTestRuns(t, sprint)

	// Review finished: one round, closed once.
	f.writeArguments(t, lead, "p1-args", map[string]any{"sprint_id": sprint, "kind": "plan"})
	series := partThreeAText(f.work.succeeded(t, lead, "p1"), "series_id")
	f.writeArguments(t, lead, "p1-added-args", map[string]any{"sprint_id": sprint, "tasks": []any{partThreeCReviewTask("correctness")}})
	planTask := partThreeATaskIDs(t, f.work.succeeded(t, lead, "p1-added"))["1.1"]
	f.writeArguments(t, lead, "p1-worker-args", partThreeCStartReviewer(planTask))
	planReviewer, _ := f.startAgentOf(t, partThreeAText(f.work.succeeded(t, lead, "p1-worker"), "worker_id"))
	f.writeArguments(t, planReviewer, "p1-pass-args", map[string]any{"task_id": planTask, "outcome": "complete",
		"verdict": "pass", "summary": "Reviewed the plan.", "grade": 9})
	f.work.succeeded(t, planReviewer, "p1-pass")
	if got := scalar[int64](t, f.db, "SELECT count(*) FROM action_triggers WHERE key LIKE 'studio:task_completed:%'"); got != 0 {
		t.Errorf("Reviewer completed %d work tasks", got)
	}
	f.writeArguments(t, lead, "p1-closed-args", map[string]any{"series_id": series, "round": 1})
	f.work.succeeded(t, lead, "p1-closed")
	if event, ran := next("the closed round"); event != "studio:review_finished" || ran != later {
		t.Errorf("The closed round ran %q at %q, wanted %q.", event, ran, later)
	}

	// Task completed: the builder's commit is in its own worktree.
	build := partThreeATask("Lexer", "build", []string{"lexer.go"})
	build["work_area"] = "debugging"
	f.writeArguments(t, lead, "added-args", map[string]any{"sprint_id": sprint, "tasks": []any{build}})
	lexer := partThreeATaskIDs(t, f.work.succeeded(t, lead, "added"))["1.2"]
	f.writeArguments(t, lead, "builder-args", partThreeAStartOnTask(lexer))
	builderID := partThreeAText(f.work.succeeded(t, lead, "builder"), "worker_id")
	builder, _ := f.startAgentOf(t, builderID)
	folder := f.worktree(t, builderID)
	commit := s1RepoWriteCommit(t, folder, "lexer.go", "package lexer\n")
	f.writeArguments(t, builder, "built-args", map[string]any{"task_id": lexer, "outcome": "complete", "summary": "Built.", "commit": commit})
	state := partThreeAText(f.work.succeeded(t, builder, "built"), "state")
	if got := scalar[int64](t, f.db, "SELECT count(*) FROM action_triggers WHERE key LIKE 'studio:task_completed:%'"); got != 0 {
		t.Errorf("%d completions before acceptance in state %s", got, state)
	}
	review := f.work.reviewOf(t, project, lexer)
	f.writeArguments(t, lead, "reviewer-args", map[string]any{"role": "reviewer", "task_id": review.GetId()})
	reviewer, _ := f.startAgentOf(t, partThreeAText(f.work.succeeded(t, lead, "reviewer"), "worker_id"))
	var evidence []string
	for line := range strings.SplitSeq(scalar[string](t, f.db, "SELECT brief FROM tasks WHERE id = $1", review.GetId()), "\n") {
		if check, _, ok := strings.Cut(line, ": <evidence>"); ok {
			evidence = append(evidence, check+": the lexer reads the last token")
		}
	}
	f.writeArguments(t, reviewer, "passed-args", map[string]any{"task_id": review.GetId(), "outcome": "complete",
		"summary": strings.Join(evidence, "\n"), "verdict": "pass", "grade": 9})
	f.work.succeeded(t, reviewer, "passed")
	f.work.task(t, project, "1.2", "the build task to be done", func(task *web.Task) bool { return task.GetState() == web.TaskState_TASK_STATE_DONE })
	event, ran := next("the pass that makes the build task done")
	if event != "studio:task_completed" || ran != commit {
		t.Errorf("Accepted task ran %s at %s, want %s", event, ran, commit)
	}
	if got := scalar[int64](t, f.db, "SELECT count(*) FROM action_triggers WHERE key LIKE 'studio:task_completed:%'"); got != 1 {
		t.Errorf("got %d task completions", got)
	}
	// Nothing repeats after a restart.
	f.server.Restart(t)
	waitForClient(t, f.page, f.id, web.RunnerState_RUNNER_STATE_ONLINE)
	if got := scalar[int64](t, f.db, "SELECT count(*) FROM action_runs"); int(got) != len(seen) {
		t.Fatalf("The server holds %d runs, want %d.", got, len(seen))
	}
}
