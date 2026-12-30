package linktest

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const (
	poolPassed = webv1.TestRunState_TEST_RUN_STATE_PASSED
	poolFailed = webv1.TestRunState_TEST_RUN_STATE_FAILED
)

// T7. The serial baseline alone takes about 24 seconds. The second run must actually
// finish in less than half that wall time and must return all 60 distinct results.
func TestTestingPoolThreeRunners(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	setTestingPoolSlots(t, f, f.runner, 1)
	items := testingPoolItems(60, "80ms")
	for item := 1; item <= 12; item++ {
		items[fmt.Sprintf("item-%02d", item)] = []testingStep{{Sleep: "1700ms"}}
	}
	definition := f.commitSuites(t, f.suiteOf("pool", items, nil))
	_, start, _ := f.lead(t, "Measure the test pool", append(testingPropose(),
		testingRun("serial", nil), nineWait("pool-ready"), testingRun("pooled", nil)))
	f.approveFirst(t, start, definition)
	serial := f.ended(t, f.runID(t, start, "serial"))
	requireRunState(t, serial, poolPassed)
	if parts := testingLeg(serial.GetRun(), "pool", "linux").GetParts(); len(parts) != 1 || parts[0].GetItemsDone() != 60 {
		t.Fatalf("The serial baseline did not run 60 items on one runner. Got %v.", parts)
	}

	second := f.startRunner(t, "Second Linux runner", testingRunnerOptions{})
	third := f.startRunner(t, "Third Linux runner", testingRunnerOptions{})
	for _, runner := range []*testingRunner{f.runner, second, third} {
		setTestingPoolSlots(t, f, runner, 1)
		seedTestingPoolPreparation(t, f, serial.GetRun().GetId(), "pool", runner)
	}
	f.release(t, start, "pool-ready")
	pooled := f.ended(t, f.runID(t, start, "pooled"))
	requireRunState(t, pooled, poolPassed)
	requireTestingPoolParts(t, pooled.GetRun(), "pool", "linux", f.runner.id, second.id, third.id)
	parts := testingLeg(pooled.GetRun(), "pool", "linux").GetParts()
	planned := []uint64{parts[0].GetPlannedMilliseconds(), parts[1].GetPlannedMilliseconds(), parts[2].GetPlannedMilliseconds()}
	if slices.Min(planned) == 0 || 5*slices.Max(planned) > 6*slices.Min(planned) {
		t.Errorf("The planned times %v milliseconds differ by more than 20 percent.", planned)
	}
	totalPlanned := planned[0] + planned[1] + planned[2]
	measured := serial.GetRun().GetTestMilliseconds()
	if measured == 0 || 5*totalPlanned < 4*measured || 5*totalPlanned > 6*measured {
		t.Errorf("The pool planned %d milliseconds of work after measuring %d milliseconds.", totalPlanned, measured)
	}
	if wall, baseline := pooled.GetRun().GetWallMilliseconds(), serial.GetRun().GetWallMilliseconds(); wall == 0 || 2*wall >= baseline {
		t.Errorf("The pool took %d milliseconds. The serial baseline took %d milliseconds.", wall, baseline)
	}
	results := testingPoolResults(t, f, pooled.GetRun().GetId())
	for _, result := range results {
		delete(items, result.GetItem())
	}
	if len(results) != 60 || len(items) != 0 {
		t.Errorf("The pool returned %d results and omitted %d of the 60 items.", len(results), len(items))
	}
}

// T8. A real runner reports macOS through the fixture option. Both Linux agent supervisors
// run Linux items and the macOS agent supervisor runs the macOS leg.
func TestTestingPoolRoutesOperatingSystems(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	setTestingPoolSlots(t, f, f.runner, 1)
	mac := f.startRunner(t, "macOS runner", testingRunnerOptions{env: map[string]string{"LGTM_RUNNER_TEST_OS": "macos"}})
	setTestingPoolSlots(t, f, mac, 1)
	definition := f.commitSuites(t, f.suiteOf("matrix", testingPoolItems(6, "100ms"),
		map[string]any{"os": []string{"linux", "macos"}, "env": map[string]string{}}))
	_, start, _ := f.lead(t, "Route both operating systems", append(testingPropose(),
		testingRun("initial", nil), nineWait("second-linux-ready"), testingRun("matrix", nil)))
	f.approveFirst(t, start, definition)
	initial := f.ended(t, f.runID(t, start, "initial"))
	requireRunState(t, initial, poolPassed)
	linux := f.startRunner(t, "Second Linux runner", testingRunnerOptions{})
	setTestingPoolSlots(t, f, linux, 1)
	for _, runner := range []*testingRunner{f.runner, linux} {
		seedTestingPoolPreparation(t, f, initial.GetRun().GetId(), "matrix", runner)
	}
	f.release(t, start, "second-linux-ready")
	matrix := f.ended(t, f.runID(t, start, "matrix"))
	requireRunState(t, matrix, poolPassed)
	requireTestingPoolParts(t, matrix.GetRun(), "matrix", "linux", f.runner.id, linux.id)
	requireTestingPoolParts(t, matrix.GetRun(), "matrix", "macos", mac.id)
}

// T9. Keep a completed result, move the unfinished item as the real runner stops,
// then replay a contradictory result through that runner's authenticated link.
func TestTestingPoolMovesOfflinePart(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	setTestingPoolSlots(t, f, f.runner, 1)
	definition := f.commitSuites(t, f.suiteOf("move", map[string][]testingStep{
		"01-complete": {{Print: "This item was completed before disconnecting."}},
		"02-move":     {{Wait: "finish-move"}},
	}, map[string]any{
		"command": map[string]string{
			"list": "test-suite list suites/move.json",
			// Each runner must receive the same uncommitted change and a clean environment.
			"run": `test "$(cat pending.txt)" = "only in the working tree" && test -z "${OPENAI_API_KEY:-}${ANTHROPIC_API_KEY:-}" && test-suite run suites/move.json {item}`,
		},
	}))
	_, start, _ := f.lead(t, "Move unfinished tests", append(testingPropose(),
		nineWriteFile("pending.txt", "only in the working tree\n"), testingRun("move", map[string]any{"scope": "changed"})))
	f.approveFirst(t, start, definition)
	runID := f.runID(t, start, "move")
	f.report(t, "02-move", func(report testingReport) bool { return report.Ended.IsZero() })
	running := f.waitRun(t, runID, "one item result to be committed", func(run *webv1.TestRun) bool {
		return run.GetItemsDone() == 1
	})
	if !running.GetRun().GetWithChanges() {
		t.Fatal("The run did not carry the pending change.")
	}
	part := testingLeg(running.GetRun(), "move", "linux").GetParts()[0]
	backup := f.startRunner(t, "Replacement runner", testingRunnerOptions{})
	setTestingPoolSlots(t, f, backup, 1)
	f.runner.run.stop(t)
	waitForClient(t, f.page, f.runner.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	// The offline grace period has no fixture option. Advance the disconnected
	// machine's recorded last contact to exercise the real sweep without sleeping.
	execute(t, f.db, "UPDATE machines SET last_seen_at = clock_timestamp() - interval '2 minutes' WHERE id = $1", f.runner.id)
	moved := f.waitRun(t, runID, "the offline part to be moved", func(run *webv1.TestRun) bool {
		return slices.ContainsFunc(testingLeg(run, "move", "linux").GetParts(), func(p *webv1.TestPart) bool {
			return p.GetId() == part.GetId() && p.GetState() == webv1.TestPartState_TEST_PART_STATE_MOVED
		})
	})
	if moved.GetRun().GetItemsDone() != 1 {
		t.Fatalf("Moving the part changed the number of completed items to %d.", moved.GetRun().GetItemsDone())
	}
	late := queueTestingPoolLateResult(t, f, part.GetId())
	startRunner(t, f.runner.opts)
	waitFor(t, testingWait, "the returning runner's late result to be acknowledged", func() bool {
		return mark(t, f.db, f.runner.id) >= late
	})
	during := f.getRun(t, runID)
	if during.GetRun().GetItemsDone() != 1 || len(during.GetFailed()) != 0 {
		t.Fatalf("The late failure changed the open run. Got %v.", during)
	}
	f.releaseItem(t, "finish-move")
	finished := f.ended(t, runID)
	requireRunState(t, finished, poolPassed)
	results := testingPoolResults(t, f, runID)
	if len(results) != 2 ||
		testingResult(results, "move", "01-complete").GetRunnerId() != f.runner.id ||
		testingResult(results, "move", "02-move").GetRunnerId() != backup.id {
		t.Fatalf("The original and replacement runners did not report one result each. Got %v.", results)
	}
}

// Hold the old job open until the agent supervisor demonstrably stops it. Only then
// release the replacement. Both runners stay connected throughout the move.
func TestTestingPoolStopsRunnerAfterRoleWithdrawal(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	setTestingPoolSlots(t, f, f.runner, 1)
	definition := f.commitSuites(t, f.suiteOf("move", map[string][]testingStep{
		"held": {{Wait: "finish-replacement"}},
	}, nil))
	_, start, _ := f.lead(t, "Stop a runner without disconnecting", append(testingPropose(), testingRun("move", nil)))
	f.approveFirst(t, start, definition)
	runID := f.runID(t, start, "move")
	old := f.report(t, "held", func(r testingReport) bool { return r.Ended.IsZero() })
	job := scalar[string](t, f.db, "SELECT id FROM test_jobs WHERE run_id=$1 AND machine_id=$2 AND kind='part' AND state='sent'", runID, f.runner.id)
	marker := filepath.Join(f.runner.opts.StateDir, "tests", "jobs", job)
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}
	backup := f.startRunner(t, "Replacement runner", testingRunnerOptions{})
	setTestingPoolSlots(t, f, backup, 1)
	if _, err := f.page.SetRunnerRoles(t.Context(), keyed(&webv1.SetRunnerRolesRequest{Id: f.runner.id, RunsAgents: true})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, testingWait, "the old runner to acknowledge the stop and release its job", func() bool {
		_, err := os.Stat(marker)
		return errors.Is(err, os.ErrNotExist) && scalar[bool](t, f.db, `SELECT EXISTS (
			SELECT FROM link_commands WHERE machine_id=$1 AND action='stop_test_job' AND outcome='done')`, f.runner.id)
	})
	f.report(t, "held", func(r testingReport) bool { return r.Folder != old.Folder && r.Ended.IsZero() })
	f.releaseItem(t, "finish-replacement")
	requireRunState(t, f.ended(t, runID), poolPassed)
	results := testingPoolResults(t, f, runID)
	if len(results) != 1 || results[0].GetRunnerId() != backup.id {
		t.Fatalf("Only the replacement should have finished the item. Got %v.", results)
	}
}

// T10. This test can take more than 20 seconds because the Go runner starts
// with an empty compiler cache and compiles three packages in separate processes.
func TestTestingPoolSelectsAffectedGoPackages(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	// The version probe inherits the working directory of the paired test. Fix
	// the toolchain so that the surrounding module cannot make Go download one.
	goProgram := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(goProgram); err != nil {
		t.Fatalf("The Go toolchain that built the test is unavailable: %v.", err)
	}
	bin := filepath.Dir(f.suite)
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\nGOTOOLCHAIN=local exec "+restGQuote(goProgram)+` "$@"`+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "uv"), []byte("#!/bin/sh\necho 'uv 0.0.17'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := f.startRunner(t, "Go runner", testingRunnerOptions{env: map[string]string{
		"PATH": strings.Join([]string{bin, "/usr/bin", "/bin"}, string(os.PathListSeparator)),
	}})
	f.row(t, runner.id, "the Go runner to report Go and the required uv", func(row *webv1.Runner) bool {
		return slices.ContainsFunc(row.GetTestTools(), func(tool *webv1.InstalledHarness) bool {
			return tool.GetHarness() == "go" && tool.GetVersion() != ""
		}) && slices.ContainsFunc(row.GetTestTools(), func(tool *webv1.InstalledHarness) bool {
			return tool.GetHarness() == "uv" && tool.GetVersion() == "0.0.17"
		})
	})
	definition := `{"suites":[{"key":"go","kind":"go","needs":{"tools":["uv>=0.0.17","go"]},"paths":["*.go","go.mod"],"go":{"packages":["./..."]},"env":{"GOTOOLCHAIN":"local","GOPROXY":"off"}}]}`
	// Approve the definition before adding go.mod, which otherwise enables the
	// shipped preset on an unconfigured repository.
	writeTestingPoolFile(t, f.checkout, ".lgtm/tests.json", definition)
	sprintNineCommit(t, f.checkout, "Propose a Go definition before adding the module")
	_, approval, _ := f.lead(t, "Approve the Go definition", testingPropose())
	f.approveFirst(t, approval, definition)
	copyTestingGoSuite(t, f.checkout)
	changed := map[string]any{"scope": "changed"}
	_, start, _ := f.lead(t, "Select Go reverse dependencies", []sprintNineAction{
		nineWriteFile("a/a.go", "package a\n\nfunc Value() int { return 2 }\n"),
		testingRun("package", changed), nineWait("change-module"),
		nineWriteFile("go.mod", "module example.test/go-suite\n\ngo 1.25.0\n"), testingRun("module", changed)})
	requireTestingGoItems(t, f, f.runID(t, start, "package"), "a", "b")
	f.release(t, start, "change-module")
	requireTestingGoItems(t, f, f.runID(t, start, "module"), "a", "b", "c")

	_, outside, _ := f.lead(t, "Edit outside the Go suite",
		[]sprintNineAction{nineWriteFile("outside.txt", "No Go input changed.\n"), testingRun("unaffected", changed)})
	noRun := f.ended(t, f.runID(t, outside, "unaffected"))
	requireRunState(t, noRun, poolPassed)
	leg := testingLeg(noRun.GetRun(), "go", "linux")
	if leg.GetState() != webv1.TestLegState_TEST_LEG_STATE_NOT_AFFECTED || leg.GetItems() != 0 || len(leg.GetParts()) != 0 {
		t.Fatalf("A change outside the suite's paths should leave the Go leg unaffected. Got %v.", leg)
	}
}

// T11. This test can take more than 20 seconds because it opens a project,
// starts a builder and reviewer, runs the tests, and opens the verdict in Chromium.
func TestTestingPoolGatesTheBuildTree(t *testing.T) {
	t.Parallel()
	const reviewGoal = "Review the test-gated build."
	f := newTestingFixtureWithReviewer(t, true)
	board := &partThreeBFixture{partThreeAFixture: &partThreeAFixture{
		sprintSevenFixture: f.sprintSevenFixture,
		work:               lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL),
	}}
	suite := f.suiteOf("gate", map[string][]testingStep{"item": {{Sleep: "100ms"}}}, nil)
	definition := f.commitSuites(t, suite)
	call := func(tool, name string) sprintNineAction {
		return nineCall(sprintSevenCall{Tool: tool, Result: name, ArgumentsFile: "args-" + name})
	}
	f.plans["Build the gated task"] = [][]sprintNineAction{append(testingPropose(),
		nineWait(partThreeAAgreed),
		nine(partThreeANoScreenChanges()),
		nineCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{"name": "Gate", "goal": "Check the submitted tree."}}),
		call("add_tasks", "tasks"), call("start_worker", "builder"), call("start_worker", "reviewer"))}
	builderTurns := [][]sprintNineAction{{
		nineWhere("builder-where"), call("finish_task", "refused"), nineWait("edit"),
		nineWriteFile("tested.txt", "These are the tested changes.\n"),
		testingRun("uncommitted", nil), call("finish_task", "wrong-tree"), call("finish_task", "not-head"),
		call("finish_task", "accepted"),
	}}
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.scenario(id, start, again)
		if !again && start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
			config.Turns = builderTurns
			if strings.HasSuffix(start.GetGoal(), reviewGoal) {
				config.Turns = [][]sprintNineAction{{call("finish_task", "verdict")}}
			}
		}
		return config
	}
	_, lead, project := f.createLead(t, "Build the gated task")
	f.approveFirst(t, lead, definition)
	board.agree(t, project, lead)
	sprintID := partThreeAText(board.succeeded(t, lead, "plan"), "sprint_id")
	restore := board.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		workflow["settings"].(map[string]any)["tests"] = true
	})
	defer restore()
	buildTask := partThreeATask("Change the source", "build", []string{"tested.txt"})
	buildTask["work_area"] = "backend"
	buildTask["done_when"] = "- [suite:gate] The gate suite passes.\n- The saved text is correct."
	buildTask["complexity_reason"] = "Reproduce the stale tree and check the committed fix."
	f.writeArguments(t, lead, "args-tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{buildTask}})
	taskID := partThreeATaskIDs(t, board.succeeded(t, lead, "tasks"))["1.1"]
	f.writeArguments(t, lead, "args-builder", map[string]any{"role": "builder", "task_id": taskID})
	worker := partThreeAText(board.succeeded(t, lead, "builder"), "worker_id")
	start := f.nextStart(t, worker, 0)
	where := f.where(t, start, "builder-where")
	finish := func(marker, commit string) {
		f.writeArguments(t, start, "args-"+marker, map[string]any{
			"task_id": taskID, "outcome": "complete", "summary": "The source has changed.", "commit": commit,
		})
	}
	finish("refused", where.Head)
	board.refusedWith(t, start, worker, "refused", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED,
		func(req *linkv1.CallToolRequest) bool {
			return req.GetFinishTask().GetCommit() == where.Head
		})
	f.release(t, start, "edit")
	run := f.ended(t, f.runID(t, start, "uncommitted"))
	requireRunState(t, run, poolPassed)
	finish("wrong-tree", where.Head)
	board.refusedWith(t, start, worker, "wrong-tree", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED,
		func(req *linkv1.CallToolRequest) bool {
			return req.GetFinishTask().GetCommit() == where.Head
		})
	commit := sprintNineCommit(t, where.Folder, "Commit exactly the tested changes")
	if !run.GetRun().GetWithChanges() || run.GetRun().GetCommit() != where.Head ||
		run.GetRun().GetTreeId() != sprintSevenGit(t, where.Folder, "rev-parse", commit+"^{tree}") {
		t.Fatalf("The run does not identify the uncommitted tree that became the new commit. Got %v.", run.GetRun())
	}
	// Issue 1173. A commit whose tree passed is refused once it is no longer the head of the
	// worker's checkout, because the runner names a tree only for the head.
	if os.WriteFile(filepath.Join(where.Folder, "untested.txt"), []byte("This change was never tested.\n"), 0o600) != nil {
		t.Fatal("Could not write the untested change.")
	}
	sprintNineCommit(t, where.Folder, "Commit an untested change on top")
	finish("not-head", commit)
	board.refusedWith(t, start, worker, "not-head", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED,
		func(req *linkv1.CallToolRequest) bool {
			return req.GetFinishTask().GetCommit() == commit
		})
	sprintSevenGit(t, where.Folder, "reset", "--quiet", "--hard", commit)
	finish("accepted", commit)
	if state := partThreeAText(board.succeeded(t, start, "accepted"), "state"); state != "review" {
		t.Fatalf("The task with a passing tree entered %q. Want review.", state)
	}
	task := partThreeALabel(board.tasks(t, project), "1.1")
	review := board.reviewOf(t, project, taskID)
	if task.GetTestRunId() != run.GetRun().GetId() ||
		!strings.Contains(review.GetBrief(), run.GetRun().GetId()) ||
		!strings.Contains(review.GetBrief(), "Test time") || !strings.Contains(review.GetBrief(), "Wall time") {
		t.Fatalf("The build task or review brief lacks the passing run and its times. Brief: %s", review.GetBrief())
	}
	trend, err := f.tests.GetTestTrend(t.Context(), connect.NewRequest(&webv1.GetTestTrendRequest{
		RepositoryId: f.repositoryID, SuiteKey: "gate",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(trend.Msg.GetPoints(), func(point *webv1.TestTrendPoint) bool {
		return point.GetRunId() == run.GetRun().GetId() && point.GetTestMilliseconds() == run.GetRun().GetTestMilliseconds() &&
			point.GetWallMilliseconds() == run.GetRun().GetWallMilliseconds() && point.GetTestMilliseconds() > 0
	}) {
		t.Fatalf("The trend did not show the passing run and its times. Got %v.", trend.Msg)
	}
	f.writeArguments(t, lead, "args-reviewer", map[string]any{
		"task_id": review.GetId(), "role": "reviewer", "task": reviewGoal,
	})
	reviewer := partThreeAText(board.succeeded(t, lead, "reviewer"), "worker_id")
	reviewStart := f.nextStart(t, reviewer, 0)
	if len(task.GetAcceptance()) != 2 {
		t.Fatalf("The task has the checks %v. Want two.", task.GetAcceptance())
	}
	f.writeArguments(t, reviewStart, "args-verdict", map[string]any{
		"task_id": review.GetId(), "outcome": "complete", "verdict": "pass", "grade": 9,
		"summary": task.GetAcceptance()[0].GetId() + ": [test result=passed] The tested tree is correct.\n" +
			task.GetAcceptance()[1].GetId() + ": The saved text matches the change.",
	})
	board.succeeded(t, reviewStart, "verdict")
	saved := board.task(t, project, task.GetLabel(), "the reviewed build task to be done", func(saved *webv1.Task) bool {
		return saved.GetState() == webv1.TaskState_TASK_STATE_DONE
	})
	// Studio ties the run of the uncommitted tree to the submission. The other check has no record.
	for i, want := range []*webv1.EvidenceContext{{Method: "test", RunId: run.GetRun().GetId(), RunResult: "passed"}, {Method: "reading"}} {
		got := saved.GetAcceptance()[i].GetObservation()
		if got.GetMethod() != want.Method || got.GetRunId() != want.RunId || got.GetRunResult() != want.RunResult ||
			i == 0 && got.GetCommit() != commit || got.GetCommit() == "" || got.GetMachineId() == "" || got.GetHarness() == "" || got.GetModelId() == "" {
			t.Errorf("Check %d has the evidence %v. Want %v.", i+1, got, want)
		}
	}
	testingPoolBrowserAt(t, f, "verdict", "/p/"+project+"/status/review", strings.TrimSpace(review.GetLabel()+" "+review.GetTitle()))
}

// T12. The browser starts the run. The main checkout has a staged file, an
// unstaged edit and a different checked-out branch to catch packing the worktree.
func TestTestingPoolOwnerRunsTheBaseBranch(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	definition := f.commitSuites(t, f.suiteOf("base", map[string][]testingStep{"base-item": {{Print: "Base branch item."}}}, nil))
	agent, start := f.repositoryAgent(t, "Approve the base branch definition", testingPropose())
	f.approveFirst(t, start, definition)
	f.idle(t, agent)
	branch := sprintSevenGit(t, f.checkout, "branch", "--show-current")
	head := sprintSevenGit(t, f.checkout, "rev-parse", branch)
	tree := sprintSevenGit(t, f.checkout, "rev-parse", branch+"^{tree}")
	sprintSevenGit(t, f.checkout, "switch", "-c", "fixture-different-head")
	writeTestingPoolFile(t, f.checkout, "suites/base.json", `{"wrong-item":[{"fail":"The checked-out branch is not the base."}]}`)
	other := sprintNineCommit(t, f.checkout, "Make the checked-out branch differ")
	writeTestingPoolFile(t, f.checkout, "staged.txt", "Keep the staged change.\n")
	sprintSevenGit(t, f.checkout, "add", "staged.txt")
	writeTestingPoolFile(t, f.checkout, "suites/base.json", `{"dirty-item":[{"fail":"The checkout is dirty."}]}`)
	index := sprintSevenGit(t, f.checkout, "write-tree")
	status := sprintSevenGit(t, f.checkout, "status", "--porcelain")

	runID := testingPoolBrowser(t, f, "start")
	run := f.ended(t, runID)
	requireRunState(t, run, poolPassed)
	if actual := run.GetRun(); actual.GetScope() != webv1.TestScope_TEST_SCOPE_ALL || actual.GetCommit() != head ||
		actual.GetTreeId() != tree || actual.GetWithChanges() || actual.GetAgentId() != "" {
		t.Fatalf("The owner's full run did not pack the base branch. Got %v.", actual)
	}
	if results := testingPoolResults(t, f, runID); len(results) != 1 || results[0].GetItem() != "base-item" {
		t.Fatalf("The run did not execute the base branch's item. Got %v.", results)
	}
	if sprintSevenGit(t, f.checkout, "rev-parse", "HEAD") != other ||
		sprintSevenGit(t, f.checkout, "branch", "--show-current") != "fixture-different-head" ||
		sprintSevenGit(t, f.checkout, "write-tree") != index ||
		sprintSevenGit(t, f.checkout, "status", "--porcelain") != status ||
		sprintNineRead(t, filepath.Join(f.checkout, "suites/base.json")) != `{"dirty-item":[{"fail":"The checkout is dirty."}]}` {
		t.Fatal("Packing the base branch changed the main checkout.")
	}
}

// T13. The dependent item fails only while its neighbor holds the lock.
func TestTestingPoolReportsFailuresBesideOthers(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	setTestingPoolSlots(t, f, f.runner, 2)
	suite := f.suiteOf("parallel", map[string][]testingStep{
		"01-holder":   nil,
		"02-conflict": nil,
	}, nil)
	definition := f.commitSuites(t, suite)
	writeTestingPoolFile(t, f.checkout, "suites/parallel.json", `{
		"01-holder":[{"hold_lock":"paired-test.lock"}],
		"02-conflict":[{"fail_while_locked":"paired-test.lock"}]
	}`)
	sprintNineCommit(t, f.checkout, "Script the lock contention")
	_, start, _ := f.lead(t, "Test lock contention", append(testingPropose(), testingRun("parallel", nil)))
	f.approveFirst(t, start, definition)
	run := f.ended(t, f.runID(t, start, "parallel"))
	requireRunState(t, run, poolFailed)
	got := testingResult(run.GetFailed(), "parallel", "02-conflict")
	if len(run.GetFailed()) != 1 || got.GetOutcome() != webv1.TestResultOutcome_TEST_RESULT_OUTCOME_FAILS_BESIDE_OTHERS ||
		!strings.Contains(got.GetOutput(), "paired-test.lock was held") {
		t.Fatalf("The parallel failure did not pass on its solo rerun with the first output retained. Got %v.", run.GetFailed())
	}
}

// T16. This test can take more than 20 seconds because it launches Chromium
// for the proposal and both outcomes of the owner's runs.
func TestTestingPoolBellFollowsOwnerRuns(t *testing.T) {
	t.Parallel()
	const builderGoal = "Propose a test definition and fail a check"
	f := newTestingFixture(t)
	suite := f.suiteOf("bell", map[string][]testingStep{"item": {{Fail: "The fixture asks this item to fail."}}}, nil)
	definition := f.commitSuites(t, suite)
	changed := definition + "\n"
	repositoryAgent, approval := f.repositoryAgent(t, "Approve the main checkout's definition", testingPropose())
	f.approveFirst(t, approval, definition)
	f.idle(t, repositoryAgent)
	f.planMu.Lock()
	f.plans[builderGoal] = [][]sprintNineAction{{
		nineWriteFile(".lgtm/tests.json", changed), testingRun("failed-check", nil),
	}}
	f.planMu.Unlock()
	_, lead, _ := f.lead(t, "Start a builder to check the proposed tests",
		[]sprintNineAction{nineCall(sprintSevenCall{
			Tool: "start_worker", Result: "builder", Arguments: modelPolicyWorkerArguments("builder", builderGoal),
		})})
	builder := sprintNineAnswer(t, f.started(t, lead, "builder")).WorkerID
	start := f.nextStart(t, builder, 0)
	check := f.runID(t, start, "failed-check")
	requireRunState(t, f.ended(t, check), poolFailed)
	proposal := f.proposal(t, changed)
	requireTestingPoolBell(t, f, proposal.GetId(), "")
	testingPoolBrowser(t, f, "reject")
	requireTestingPoolBell(t, f, "", "")
	ownerFail := startTestingPoolOwnerRun(t, f)
	requireRunState(t, f.ended(t, ownerFail), poolFailed)
	requireTestingPoolBell(t, f, "", ownerFail)
	testingPoolBrowser(t, f, "bell-failed")
	writeTestingPoolFile(t, f.checkout, "suites/bell.json", `{"item":[{"print":"The owner fixed the item."}]}`)
	sprintNineCommit(t, f.checkout, "Fix the owner's test")
	requireRunState(t, f.ended(t, startTestingPoolOwnerRun(t, f)), poolPassed)
	requireTestingPoolBell(t, f, "", "")
	testingPoolBrowser(t, f, "bell-clear")
}

// T18. Three full runs use real test times. The first measures about 37 seconds
// of test time, and the next two measure over 60 seconds each. They run in parallel.
func TestTestingPoolProposesAndAcceptsABudget(t *testing.T) {
	t.Parallel()
	f := newTestingFixture(t)
	setTestingPoolSlots(t, f, f.runner, 4)
	budget := f.suiteOf("budget", testingPoolItems(16, "2300ms"), nil)
	failing := f.suiteOf("broken", map[string][]testingStep{"fail": {{Fail: "No proposed budget for a failed suite."}}}, nil)
	definition := f.commitSuites(t, budget, failing)
	agent, start := f.repositoryAgent(t, "Approve the suites without budgets", testingPropose())
	f.approveFirst(t, start, definition)
	f.idle(t, agent)
	firstID := startTestingPoolOwnerRun(t, f)
	first := f.ended(t, firstID)
	requireRunState(t, first, poolFailed)
	leg := testingLeg(first.GetRun(), "budget", "linux")
	if measured := leg.GetTestMilliseconds(); measured <= 33333 || measured > 40000 {
		t.Fatalf("The fixture measured %d milliseconds. A 60-second proposal needs more than 33,333 and at most 40,000 milliseconds.", measured)
	}
	got := testingPoolBudget(t, f, "budget")
	if got.GetProposedSuiteBudgetSeconds() != 60 || got.GetProposedFromRunId() != firstID || got.SuiteBudgetSeconds != nil ||
		testingPoolBudget(t, f, "broken").GetProposedSuiteBudgetSeconds() != 0 {
		t.Fatalf("The first full run did not propose an unapplied 60-second budget only for the passing suite. Got %v.", got)
	}
	// The budget counts the sum of the item durations across runners. Spread
	// the two minute-long workloads over four runners after the real baseline
	// has supplied the item estimates. Only the preparation estimates are seeded.
	seedTestingPoolPreparation(t, f, firstID, "budget", f.runner)
	for number := 2; number <= 4; number++ {
		runner := f.startRunner(t, fmt.Sprintf("Budget runner %d", number), testingRunnerOptions{})
		setTestingPoolSlots(t, f, runner, 4)
		seedTestingPoolPreparation(t, f, firstID, "budget", runner)
	}
	slow, err := json.Marshal(testingPoolItems(16, "4s"))
	if err != nil {
		t.Fatal(err)
	}
	writeTestingPoolFile(t, f.checkout, "suites/budget.json", string(slow))
	writeTestingPoolFile(t, f.checkout, "suites/broken.json", `{"fail":[{"print":"This later run passes."}]}`)
	sprintNineCommit(t, f.checkout, "Make the passing suite take more than one minute of test time")
	second := f.ended(t, startTestingPoolOwnerRun(t, f))
	requireRunState(t, second, poolPassed)
	leg = testingLeg(second.GetRun(), "budget", "linux")
	if leg.GetTestMilliseconds() <= 60000 || leg.SuiteBudgetMilliseconds != nil ||
		testingPoolBudget(t, f, "budget").GetProposedFromRunId() != firstID {
		t.Fatalf("The second full run did not exceed the original, unapplied proposal. Got %v.", leg)
	}
	testingPoolBrowser(t, f, "accept")
	got = testingPoolBudget(t, f, "budget")
	if got.GetSuiteBudgetSeconds() != 60 || got.ProposedSuiteBudgetSeconds != nil {
		t.Fatalf("Accept did not save the 60-second budget and remove its proposal. Got %v.", got)
	}
	third := f.ended(t, startTestingPoolOwnerRun(t, f))
	requireRunState(t, third, webv1.TestRunState_TEST_RUN_STATE_OVER_BUDGET)
	if leg = testingLeg(third.GetRun(), "budget", "linux"); leg.GetSuiteBudgetMilliseconds() != 60000 ||
		leg.GetState() != webv1.TestLegState_TEST_LEG_STATE_OVER_BUDGET {
		t.Fatalf("The accepted budget did not apply to the slow suite. Got %v.", leg)
	}
}

func setTestingPoolSlots(t *testing.T, f *testingFixture, runner *testingRunner, slots uint32) {
	t.Helper()
	_, err := f.page.SetRunnerRoles(t.Context(), keyed(&webv1.SetRunnerRolesRequest{
		Id: runner.id, RunsTests: true, TestSlots: slots,
	}))
	if err != nil {
		t.Fatalf("Could not set %d test slots on the runner: %v.", slots, err)
	}
	f.row(t, runner.id, "the test slots and tools to reach the machine page", func(row *webv1.Runner) bool {
		return row.GetTestSlots() == slots && len(row.GetTestTools()) > 0
	})
}

func testingPoolItems(count int, duration string) map[string][]testingStep {
	items := make(map[string][]testingStep, count)
	for item := 1; item <= count; item++ {
		items[fmt.Sprintf("item-%02d", item)] = []testingStep{{Sleep: duration}}
	}
	return items
}

// Install a small preparation measurement as if the runner had served this
// repository before. Item durations must come from the actual baseline run.
// The cold preparation estimate alone exceeds the length of the scripted suite.
func seedTestingPoolPreparation(t *testing.T, f *testingFixture, runID, suite string, runner *testingRunner) {
	t.Helper()
	execute(t, f.db, `
INSERT INTO test_jobs (id, run_id, suite_key, os, kind, machine_id, state, prepare_ms, ended_at)
VALUES ($1, $2, $3, 'linux', 'part', $4, 'finished', 10, clock_timestamp())`,
		newPairedID(), runID, suite, runner.id)
}

func requireTestingPoolParts(t *testing.T, run *webv1.TestRun, suiteName, platform string, runnerIDs ...string) {
	t.Helper()
	leg := testingLeg(run, suiteName, platform)
	got := make([]string, 0, len(leg.GetParts()))
	for _, part := range leg.GetParts() {
		if part.GetState() != webv1.TestPartState_TEST_PART_STATE_FINISHED || part.GetItemsDone() != part.GetItems() ||
			part.GetItemsDone() == 0 {
			t.Errorf("The %s part did not finish its assigned items. Got %v.", platform, part)
		}
		got = append(got, part.GetRunnerId())
	}
	slices.Sort(got)
	slices.Sort(runnerIDs)
	if !slices.Equal(got, runnerIDs) {
		t.Fatalf("The %s leg ran on %v. Want %v.", platform, got, runnerIDs)
	}
}

func testingPoolResults(t *testing.T, f *testingFixture, runID string) []*webv1.TestResult {
	t.Helper()
	results, err := f.tests.ListTestResults(t.Context(), connect.NewRequest(&webv1.ListTestResultsRequest{
		RunId: runID, PageSize: 100,
	}))
	if err != nil {
		t.Fatalf("Could not read the test results: %v.", err)
	}
	if results.Msg.GetNextPageToken() != "" {
		t.Fatal("The fixture has more results than fit on one page.")
	}
	return results.Msg.GetResults()
}

// The runner's durable queue holds the report that would have been buffered
// had an item finished just before disconnection. The real runner numbers and
// replays it on return, and the server's persisted mark proves acknowledgement.
func queueTestingPoolLateResult(t *testing.T, f *testingFixture, jobID string) uint64 {
	t.Helper()
	const reportVersion = 1
	report := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
		JobId: jobID,
		Results: []*linkv1.TestItemResult{{
			Item: "02-move", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED,
			DurationMilliseconds: 1, Output: proto.String("A late failure from the old part."),
		}},
	}}}
	payload, err := (proto.MarshalOptions{}).MarshalAppend([]byte{reportVersion}, report)
	if err != nil {
		t.Fatal(err)
	}
	var number uint64
	withClosedRunnerDB(t, f.runner.opts, true, func(db *bolt.DB) error {
		return db.Update(func(tx *bolt.Tx) error {
			meta, events := tx.Bucket([]byte("meta")), tx.Bucket([]byte("events"))
			if meta == nil || events == nil || len(meta.Get([]byte("next"))) != 8 {
				return errors.New("the stopped runner's numbered queue is missing")
			}
			number = binary.BigEndian.Uint64(meta.Get([]byte("next")))
			if err := events.Put(binary.BigEndian.AppendUint64(nil, number), payload); err != nil {
				return err
			}
			return meta.Put([]byte("next"), binary.BigEndian.AppendUint64(nil, number+1))
		})
	})
	return number
}

func writeTestingPoolFile(t *testing.T, checkout, name, content string) {
	t.Helper()
	path := filepath.Join(checkout, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func copyTestingGoSuite(t *testing.T, checkout string) {
	t.Helper()
	for _, file := range []string{"go.mod", "a/a.go", "a/a_test.go", "b/b.go", "b/b_test.go", "c/c_test.go"} {
		data := sprintNineRead(t, filepath.Join("testdata", "go-suite", file))
		writeTestingPoolFile(t, checkout, file, data)
	}
	sprintNineCommit(t, checkout, "Add the Go package selection fixture")
}

func requireTestingGoItems(t *testing.T, f *testingFixture, runID string, packages ...string) {
	t.Helper()
	run := f.ended(t, runID)
	requireRunState(t, run, poolPassed)
	var got []string
	for _, result := range testingPoolResults(t, f, runID) {
		got = append(got, result.GetItem())
	}
	slices.Sort(got)
	var want []string
	for _, pkg := range packages {
		want = append(want, "example.test/go-suite/"+pkg+" TestValue")
	}
	if !slices.Equal(got, want) {
		t.Fatalf("The changed Go run executed %v. Want %v.", got, want)
	}
}

func startTestingPoolOwnerRun(t *testing.T, f *testingFixture) string {
	t.Helper()
	reply, err := f.tests.StartTestRun(t.Context(), keyed(&webv1.StartTestRunRequest{RepositoryId: f.repositoryID}))
	if err != nil {
		t.Fatalf("The owner could not run the full suite: %v.", err)
	}
	if reply.Msg.GetRun().GetId() == "" {
		t.Fatal("The owner started no full run.")
	}
	return reply.Msg.GetRun().GetId()
}

func testingPoolBudget(t *testing.T, f *testingFixture, suite string) *webv1.TestBudget {
	t.Helper()
	for _, budget := range f.settings(t).GetBudgets() {
		if budget.GetSuiteKey() == suite {
			return budget
		}
	}
	t.Fatalf("The repository's settings did not include the %q suite.", suite)
	return nil
}

func requireTestingPoolBell(t *testing.T, f *testingFixture, proposalID, runID string) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	watch, err := f.tests.WatchTestBell(ctx, connect.NewRequest(&webv1.WatchTestBellRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatalf("The bell did not send an initial list: %v.", watch.Err())
	}
	want := 0
	if proposalID != "" || runID != "" {
		want = 1
	}
	rows := watch.Msg().GetAll().GetEntries()
	if len(rows) != want || (want == 1 && (rows[0].GetRepositoryId() != f.repositoryID ||
		rows[0].GetProposal().GetId() != proposalID || rows[0].GetFailedRun().GetId() != runID)) {
		t.Fatalf("The bell did not show the expected proposal %q and owner run %q. Got %v.", proposalID, runID, rows)
	}
}

// Serve the built website and the real server on one origin. The browser
// reaches it by the existing Unix socket bridge from a loopback-only namespace.
func testingPoolBrowser(t *testing.T, f *testingFixture, action string) string {
	t.Helper()
	return testingPoolBrowserAt(t, f, action, "/r/"+f.repositoryID+"/tests", "")
}

func testingPoolBrowserAt(t *testing.T, f *testingFixture, action, path, reviewLabel string) string {
	t.Helper()
	return runPairedBrowser(t, f.server.URL, action, testingPoolBrowserScript,
		"LGTM_POOL_PATH="+path, "LGTM_POOL_ACTION="+action, "LGTM_POOL_REVIEW_LABEL="+reviewLabel)
}

const testingPoolBrowserScript = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { exact, signIn } from './src/client/ui/e2e/real-server/support.ts';

const { LGTM_POOL_URL, LGTM_POOL_PATH, LGTM_POOL_ACTION, LGTM_POOL_REVIEW_LABEL } = process.env;
const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: LGTM_POOL_URL, viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(20_000);
  const check = expect.configure({ timeout: 20_000 });
  await signIn(page);
  await page.goto('/#' + LGTM_POOL_PATH);

  switch (LGTM_POOL_ACTION) {
    case 'start':
      await page.getByRole('button', { name: 'Run all tests', ...exact }).click();
      await check(page).toHaveURL(/[?&]run=[0-9a-f-]{36}/);
      console.log(new URLSearchParams(new URL(page.url()).hash.split('?')[1]).get('run'));
      break;
    case 'verdict': {
      const row = page.getByRole('table', { name: 'Task reviews', ...exact }).getByRole('row').filter({
        has: page.getByRole('link', { name: LGTM_POOL_REVIEW_LABEL, ...exact }),
      });
      await check(row).toContainText('Pass');
      await check(row).toContainText('Test time');
      await check(row).toContainText('Wall time');
      break;
    }
    case 'reject':
      await page.getByRole('button', { name: /1 test proposal/ }).click();
      await page.getByText(/^Proposal for the tests of /).click();
      await page.getByRole('button', { name: 'Reject', ...exact }).click();
      await check(page.getByRole('button', { name: /test proposal/ })).toHaveCount(0);
      break;
    case 'bell-failed':
      await page.getByRole('button', { name: /1 failed test run/ }).click();
      await check(page.getByText(/^Failed · full run of /)).toBeVisible();
      break;
    case 'bell-clear':
      await check(page.getByRole('button', { name: /No open requests/i })).toBeVisible();
      await check(page.getByRole('button', { name: /failed test run/ })).toHaveCount(0);
      break;
    case 'accept': {
      const suite = page.getByRole('region', { name: 'Budgets', ...exact }).getByRole('group', { name: 'budget', ...exact });
      const proposal = suite.getByRole('group', { name: 'Proposed budget', ...exact });
      const saved = suite.getByRole('spinbutton', { name: 'Budget of the suite', ...exact });
      await check(proposal.getByRole('spinbutton', { name: 'Proposed budget', ...exact })).toHaveValue('60');
      await check(saved).toHaveValue('');
      await proposal.getByRole('button', { name: 'Accept', ...exact }).click();
      await check(saved).toHaveValue('60');
      await check(proposal).toHaveCount(0);
      break;
    }
    default:
      throw new Error('Unknown browser action.');
  }
} finally {
  await browser?.close();
  await closeBridge();
}
`
