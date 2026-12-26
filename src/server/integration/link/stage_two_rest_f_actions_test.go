package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// F1. The repository's four action files list with their triggers, jobs and steps, and each opens in
// Files with the text of the repository.
func TestStageTwoRestF1ListsAndOpensActions(t *testing.T) {
	t.Parallel()
	f := newRestFFixture(t, false)
	files := f.list(t, &webv1.ListActionsRequest{RepositoryId: f.repositoryID})
	paths := make([]string, 0, len(files))
	byPath := make(map[string]*webv1.ActionFile, len(files))
	for _, file := range files {
		paths = append(paths, file.GetPath())
		byPath[file.GetPath()] = file
	}
	slices.Sort(paths)
	if want := []string{restFCheck, restFFull, restFMatrix, restFSlow}; !slices.Equal(paths, want) {
		t.Fatalf("The repository lists the action files %v, want %v.", paths, want)
	}
	lines := func(file *webv1.ActionFile) string { return strings.Join(file.GetTriggerLines(), "\n") }

	check := byPath[restFCheck]
	if check.GetName() != "Check" || !strings.Contains(lines(check), "push") || !strings.Contains(lines(check), "work") ||
		!strings.Contains(lines(check), "workflow_dispatch") {
		t.Errorf("check.yml lists the name %q and the trigger lines %q, want Check on push to work and by hand.",
			check.GetName(), check.GetTriggerLines())
	}
	if jobs := check.GetJobs(); len(jobs) != 1 || jobs[0].GetId() != "test" || jobs[0].GetName() != "Test" || len(jobs[0].GetSteps()) != 3 {
		t.Errorf("check.yml lists the jobs %v, want the job test named Test with three steps.", jobs)
	} else {
		steps := jobs[0].GetSteps()
		if steps[0].GetUses() != "actions/checkout@v4" || steps[1].GetName() != "Run the tests" ||
			!strings.Contains(steps[1].GetRun(), "first line") || !steps[1].GetSupported() || steps[2].GetName() != "Report" {
			t.Errorf("check.yml lists the steps %v, want the checkout, Run the tests with its script, and Report.", steps)
		}
	}
	if full := byPath[restFFull]; full.GetName() != "Full run" || !strings.Contains(lines(full), "pull_request") ||
		len(full.GetJobs()) != 1 || full.GetJobs()[0].GetName() != "Suite" {
		t.Errorf("full.yml lists %v, want Full run on pull_request with the job Suite.", full)
	}
	matrix := byPath[restFMatrix]
	jobIDs := make([]string, 0, len(matrix.GetJobs()))
	for _, job := range matrix.GetJobs() {
		jobIDs = append(jobIDs, job.GetId())
	}
	slices.Sort(jobIDs)
	if matrix.GetName() != "Matrix" || !slices.Equal(jobIDs, []string{"database", "unit"}) ||
		!slices.ContainsFunc(matrix.GetUnsupported(), func(key string) bool { return strings.Contains(key, "services") }) {
		t.Errorf("matrix.yml lists the name %q, the jobs %v and the keys not run here %v, want Matrix, database and unit, and services.",
			matrix.GetName(), jobIDs, matrix.GetUnsupported())
	}
	if slow := byPath[restFSlow]; slow.GetName() != "Slow" || len(slow.GetJobs()) != 1 || len(slow.GetJobs()[0].GetSteps()) != 1 ||
		slow.GetJobs()[0].GetSteps()[0].GetName() != "Sleep" {
		t.Errorf("slow.yml lists %v, want Slow with the one step Sleep.", slow)
	}

	// "Open in Files" reads the file in the same checkout.
	for _, path := range paths {
		opened := f.read(t, f.main, path, 0)
		if want := restFTestdata(t, path); string(opened.GetData()) != want || opened.GetMore() {
			t.Errorf("Files opened %s with %q, want the repository's text %q.", path, opened.GetData(), want)
		}
	}
}

// F2. The owner runs the project's check. It runs on the lead's head commit in a temporary worktree,
// which is gone afterwards. Each step's state and log grow while it runs. The run ends passed with the
// counts of its JUnit report, its commit, branch and times.
//
// The check starts a server, a runner and a lead, and runs the pinned agent runner, so it can take longer than 20
// seconds on a loaded host; it waits for no limit of the product.
func TestStageTwoRestF2RunProgressesAndEnds(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	project, lead, _ := f.project(t, "Run the check of the project.", webv1.ProjectKind_PROJECT_KIND_UNSPECIFIED, nil)
	worktree := f.idle(t, lead).GetWorktreePath()
	f.roles(t, project, restFCheck, restFFull)
	s1RepoWriteCommit(t, worktree, "feature.txt", "The lead's work.\n")
	head, branch := restFHead(t, worktree)
	if err := os.WriteFile(filepath.Join(worktree, "uncommitted.txt"), []byte("Not committed.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{ProjectId: project})

	asked := f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFCheck,
		Inputs: map[string]*structpb.Value{"hold": structpb.NewBoolValue(true)}})
	if asked.GetCommit() != head || asked.GetBranch() != branch || asked.GetRole() != webv1.ActionRole_ACTION_ROLE_CHECK ||
		asked.GetName() != "Check" || asked.GetRunnerId() != f.id || asked.GetCreatedAt() == nil {
		t.Errorf("RunAction returned the run %v, want Check on %s of %s as the check, on the lead's machine.", asked, head, branch)
	}
	running := runs.wait(t, "the step Run the tests to run", func(run *webv1.ActionRun) bool {
		if run.GetId() != asked.GetId() || len(run.GetJobs()) != 1 || len(run.GetJobs()[0].GetSteps()) != 3 {
			return false
		}
		return run.GetJobs()[0].GetSteps()[1].GetState() == webv1.RunState_RUN_STATE_RUNNING
	})
	tests := restFStep(t, running, 0, "Run the tests")
	steps := running.GetJobs()[0].GetSteps()
	if running.GetState() != webv1.RunState_RUN_STATE_RUNNING || running.GetStartedAt() == nil || running.GetEndedAt() != nil ||
		steps[0].GetState() != webv1.RunState_RUN_STATE_PASSED || steps[tests].GetStartedAt() == nil ||
		steps[2].GetState() != webv1.RunState_RUN_STATE_QUEUED {
		t.Errorf("While its second step runs, the run is %s with the steps %v, want running with the first passed and the last queued.",
			running.GetState(), steps)
	}
	temporary := filepath.Join(f.root, "actions", asked.GetId())
	if info, err := os.Stat(temporary); err != nil || !info.IsDir() {
		t.Errorf("The run's temporary worktree %s is not there while it runs (%v).", temporary, err)
	}
	if list := sprintSevenGit(t, worktree, "worktree", "list", "--porcelain"); strings.Contains(list, "worktree "+temporary+"\n") {
		t.Errorf("The private checkout shares the source Git directory at %s: %s", temporary, list)
	}
	if _, err := os.Stat(filepath.Join(temporary, "uncommitted.txt")); err == nil {
		t.Error("The run's worktree holds a change that the lead did not commit.")
	}
	early := f.waitLog(t, asked.GetId(), 0, tests, "first line on "+head)
	if strings.Contains(early, "second line") {
		t.Errorf("The log of the held step already shows its second line: %q", early)
	}

	f.release(t, asked.GetId())
	ended := runs.ended(t, asked.GetId())
	if ended.GetState() != webv1.RunState_RUN_STATE_PASSED || ended.GetCommit() != head || ended.GetBranch() != branch ||
		ended.GetPath() != restFCheck || ended.GetRole() != webv1.ActionRole_ACTION_ROLE_CHECK {
		t.Errorf("The run ended as %v, want passed on %s of %s as the check.", ended, head, branch)
	}
	if counts := ended.GetTests(); counts == nil || counts.GetPassed() != 3 || counts.GetFailed() != 0 || counts.GetSkipped() != 1 ||
		len(counts.GetFailures()) != 0 {
		t.Errorf("The run counts the tests %v, want 3 passed, 0 failed and 1 skipped.", counts)
	}
	created, started, finished := ended.GetCreatedAt().AsTime(), ended.GetStartedAt().AsTime(), ended.GetEndedAt().AsTime()
	if ended.GetStartedAt() == nil || ended.GetEndedAt() == nil || started.Before(created) || finished.Before(started) {
		t.Errorf("The run was created at %s, started at %s and ended at %s, want them in that order.", created, started, finished)
	}
	for i, step := range ended.GetJobs()[0].GetSteps() {
		if step.GetState() != webv1.RunState_RUN_STATE_PASSED || step.GetStartedAt() == nil || step.GetEndedAt() == nil {
			t.Errorf("Step %d of the finished run is %v, want passed with its times.", i, step)
		}
	}
	if log := f.stepLog(t, asked.GetId(), 0, tests); !strings.Contains(log, "first line on "+head) || !strings.Contains(log, "second line") {
		t.Errorf("The log of the finished step is %q, want both of its lines.", log)
	}
	waitFor(t, 20*time.Second, "the run's temporary worktree to be removed", func() bool {
		_, err := os.Stat(temporary)
		return os.IsNotExist(err)
	})
	if list := sprintSevenGit(t, worktree, "worktree", "list", "--porcelain"); strings.Contains(list, temporary) {
		t.Errorf("Git still lists the run's temporary worktree: %s", list)
	}
}

// F3, first half. A failing test gives a failed run with its failures. A file with a matrix runs each of
// its jobs, and a job with services is refused at its start, naming the key. A second run on the machine
// waits as queued. Cancel stops a running step's process group. A runner that never takes the run gives an
// errored run.
//
// The check starts a server, a runner and a lead, and runs the pinned agent runner five times, so it takes
// longer than 20 seconds; it waits 2 seconds to see that a queued run stays queued.
func TestStageTwoRestF3FailuresRefusalsAndCancellation(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	project, lead, _ := f.project(t, "Run the failing actions.", webv1.ProjectKind_PROJECT_KIND_UNSPECIFIED, nil)
	worktree := f.idle(t, lead).GetWorktreePath()
	f.roles(t, project, restFCheck, restFFull)
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{ProjectId: project})

	// A failing test.
	s1RepoWriteCommit(t, worktree, "broken", "The suite fails on this commit.\n")
	failed := runs.ended(t, f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFFull}).GetId())
	counts := failed.GetTests()
	if failed.GetState() != webv1.RunState_RUN_STATE_FAILED || failed.GetRole() != webv1.ActionRole_ACTION_ROLE_FULL_RUN ||
		counts.GetPassed() != 1 || counts.GetFailed() != 1 || len(counts.GetFailures()) != 1 {
		t.Errorf("The full run on the broken commit ended as %v, want failed with 1 passed and 1 failed test.", failed)
	} else if failure := counts.GetFailures()[0]; !strings.Contains(failure.GetName(), "TestBad") ||
		failure.GetFile() != "pkg/bad_test.go" || !strings.Contains(failure.GetMessage(), "want 2, got 3") {
		t.Errorf("The failed test is %v, want TestBad in pkg/bad_test.go with its message.", failure)
	}
	if suite := restFStep(t, failed, 0, "Run the suite"); failed.GetJobs()[0].GetSteps()[suite].GetState() != webv1.RunState_RUN_STATE_FAILED ||
		failed.GetJobs()[0].GetSteps()[suite].GetExitCode() != 1 {
		t.Errorf("The failing step is %v, want failed with the exit code 1.", failed.GetJobs()[0].GetSteps()[suite])
	}

	// A matrix runs each of its jobs, and the job with services is refused at its start.
	matrix := runs.ended(t, f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFMatrix}).GetId())
	var units []int
	database := -1
	for i, job := range matrix.GetJobs() {
		switch {
		case strings.HasPrefix(job.GetName(), "Unit"):
			units = append(units, i)
		case job.GetName() == "Database":
			database = i
		}
	}
	if len(units) != 2 || database < 0 || matrix.GetState() == webv1.RunState_RUN_STATE_PASSED ||
		!strings.Contains(matrix.GetReason(), "services") {
		t.Errorf("The matrix run ended as %v, want two Unit jobs and a refused Database job whose reason names services.", matrix)
	}
	for _, i := range units {
		job := matrix.GetJobs()[i]
		for _, step := range job.GetSteps() {
			if step.GetState() != webv1.RunState_RUN_STATE_PASSED {
				t.Errorf("The step %q of the job %q is %s, want passed.", step.GetName(), job.GetName(), step.GetState())
			}
		}
		part := "part one"
		if strings.Contains(job.GetName(), "two") {
			part = "part two"
		}
		f.waitLog(t, matrix.GetId(), i, 0, part)
	}

	// A second run waits while the machine runs one, and a cancellation stops the running step's processes.
	slow := f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFSlow})
	runs.wait(t, "the slow step to run", func(run *webv1.ActionRun) bool {
		return run.GetId() == slow.GetId() && len(run.GetJobs()) == 1 &&
			run.GetJobs()[0].GetSteps()[0].GetState() == webv1.RunState_RUN_STATE_RUNNING
	})
	child := f.waitForProcess(t, slow.GetId(), "child")
	shell := f.waitForProcess(t, slow.GetId(), "shell")
	queued := f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFCheck})
	time.Sleep(2 * time.Second)
	if now := runs.wait(t, "the second run in the watch", func(run *webv1.ActionRun) bool { return run.GetId() == queued.GetId() }); now.GetState() != webv1.RunState_RUN_STATE_QUEUED ||
		now.GetStartedAt() != nil || len(now.GetJobs()) != 0 {
		t.Errorf("The second run on the busy machine is %v, want queued without a start.", now)
	}
	if _, err := f.actions.CancelActionRun(t.Context(), s1RepoKeyed(&webv1.CancelActionRunRequest{RunId: slow.GetId()})); err != nil {
		t.Fatalf("Could not cancel the slow run: %v.", err)
	}
	if cancelled := runs.ended(t, slow.GetId()); cancelled.GetState() != webv1.RunState_RUN_STATE_CANCELLED {
		t.Errorf("The cancelled run ended as %v, want cancelled.", cancelled)
	}
	shell()
	child()
	if next := runs.ended(t, queued.GetId()); next.GetState() != webv1.RunState_RUN_STATE_PASSED {
		t.Errorf("The queued run ended as %v after the cancellation, want passed.", next)
	}

	// A run that the runner never takes.
	untaken := restFSlow
	f.untaken.Store(&untaken)
	refused := runs.ended(t, f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFSlow}).GetId())
	f.untaken.Store(nil)
	if refused.GetState() != webv1.RunState_RUN_STATE_ERRORED || refused.GetStartedAt() != nil ||
		!slices.Contains([]string{"The machine did not take the run.", "The machine does not know this checkout."}, refused.GetReason()) {
		t.Errorf("The run that the runner did not take ended as %v, want errored without a start and with the reason of the refusal.", refused)
	}
}

// F3, second half. A push through LGTM Studio starts the action whose trigger names the branch, and an
// agent's run_action starts a run that names the agent, and the agent hears its outcome.
//
// The check starts a server, a runner, a repository agent and a lead, so it can take longer than 20 seconds
// on a loaded host; it waits for no limit of the product.
func TestStageTwoRestF3TriggersAndAgents(t *testing.T) {
	t.Parallel()
	const repositoryGoal, leadGoal = "Merge the finished project.", "Run the check from the agent."
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	f.setPlan(func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch {
		case start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "merge_project", Result: "merge", ArgumentsFile: "merge-args"}),
				sevenText("the repository agent merged the project")}}
		case openingGoal(start) == leadGoal:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "run_action", Result: "run-action", ArgumentsFile: "run-action-args"}),
				sevenText("the lead queued the check")}}
		}
		return config
	})
	_, _, repositoryStart := f.project(t, repositoryGoal, webv1.ProjectKind_PROJECT_KIND_REPOSITORY, nil)
	work := "work"
	project, lead, leadStart := f.project(t, leadGoal, webv1.ProjectKind_PROJECT_KIND_UNSPECIFIED, &work)
	worktree := f.worktree(t, lead)
	if listed := f.list(t, &webv1.ListActionsRequest{ProjectId: project}); len(listed) != 4 {
		t.Errorf("The project lists %d action files, want 4.", len(listed))
	}
	head := s1RepoWriteCommit(t, worktree, "agent.txt", "The lead's change.\n")
	_, branch := restFHead(t, worktree)
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{ProjectId: project})

	// Keep the machine busy so the agent must receive its receipt before its run starts.
	blocking := f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFCheck,
		Inputs: map[string]*structpb.Value{"hold": structpb.NewBoolValue(true)}})
	runs.wait(t, "the owner's held check to start", func(run *webv1.ActionRun) bool {
		return run.GetId() == blocking.GetId() && run.GetState() == webv1.RunState_RUN_STATE_RUNNING
	})
	f.writeArguments(t, leadStart, "run-action-args", map[string]any{"path": restFCheck, "commit": head})
	receipt := f.work.succeeded(t, leadStart, "run-action")
	runID := partThreeAText(receipt, "run_id")
	if runID == "" || runID == blocking.GetId() || partThreeAText(receipt, "state") != "queued" {
		t.Fatalf("run_action returned %q, want a queued receipt for a new run.", receipt)
	}
	queued := runs.wait(t, "the agent's run in the watch", func(run *webv1.ActionRun) bool {
		return run.GetId() == runID
	})
	if queued.GetState() != webv1.RunState_RUN_STATE_QUEUED || queued.GetStartedAt() != nil {
		t.Fatalf("The receipt names %v, want a queued run with no start time.", queued)
	}
	f.release(t, blocking.GetId())
	ran := runs.ended(t, runID)
	if ran.GetState() != webv1.RunState_RUN_STATE_PASSED || ran.GetCommit() != head || ran.GetBranch() != branch || ran.GetPath() != restFCheck {
		t.Errorf("The agent's run ended as %v, want check.yml passed on %s of %s.", ran, head, branch)
	}
	if starter, agentID, _ := f.starter(t, runID); starter != "agent" || agentID != lead {
		t.Errorf("The server records the agent's run as started by %s %q, want the agent %s.", starter, agentID, lead)
	}
	heard := "The action run Check of " + restFCheck + " on " + branch + " at " + head[:12] + " passed."
	f.waitThread(t, lead, "the lead to hear the end of its run", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE && strings.Contains(item.GetText(), heard)
		})
	})

	// A merge into work is a push to work, which starts check.yml in the repository on the merge commit.
	before := sprintSevenGit(t, f.checkout, "rev-parse", "work")
	repositoryRuns := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	f.writeArguments(t, repositoryStart, "merge-args", map[string]any{"project_id": project})
	if outcome := partThreeAText(f.work.succeeded(t, repositoryStart, "merge"), "outcome"); outcome != "sent" {
		t.Fatalf("merge_project into work answered %q, want sent.", outcome)
	}
	var merged string
	waitFor(t, restFRunWait, "the merge commit on work", func() bool {
		merged = sprintSevenGit(t, f.checkout, "rev-parse", "work")
		return merged != before
	})
	pushed := repositoryRuns.wait(t, "the run of the push to work", func(run *webv1.ActionRun) bool {
		return run.GetCommit() == merged
	})
	if pushed.GetPath() != restFCheck || pushed.GetBranch() != "work" || pushed.GetProjectId() != "" ||
		pushed.GetRepositoryId() != f.repositoryID {
		t.Errorf("The push to work started %v, want check.yml of the repository on work.", pushed)
	}
	if ended := repositoryRuns.ended(t, pushed.GetId()); ended.GetState() != webv1.RunState_RUN_STATE_PASSED {
		t.Errorf("The run of the push ended as %v, want passed.", ended)
	}
	if starter, _, trigger := f.starter(t, pushed.GetId()); starter != "trigger" || trigger != "push" {
		t.Errorf("The server records the run of the push as started by %s %q, want the trigger push.", starter, trigger)
	}
	for _, run := range repositoryRuns.watch.all() {
		if run.GetCommit() == merged && run.GetId() != pushed.GetId() {
			t.Errorf("The push to work also started %s, whose trigger does not name work.", run.GetPath())
		}
	}
}

// F4. Runs filter by action. A failed full run on the project's branch marks the view, and a passed one
// clears it. Status shows the newest check and full run.
//
// The check starts a server, a runner and a lead, and runs the pinned agent runner three times, so it can take
// longer than 20 seconds on a loaded host; it waits for no limit of the product.
func TestStageTwoRestF4PastRunsMarkAndStatus(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	project, lead, _ := f.project(t, "Keep the full run green.", webv1.ProjectKind_PROJECT_KIND_UNSPECIFIED, nil)
	worktree := f.idle(t, lead).GetWorktreePath()
	f.roles(t, project, restFCheck, restFFull)
	_, branch := restFHead(t, worktree)
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{ProjectId: project})

	check := runs.ended(t, f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFCheck}).GetId())
	s1RepoWriteCommit(t, worktree, "broken", "The suite fails on this commit.\n")
	failed := runs.ended(t, f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFFull}).GetId())
	if failed.GetState() != webv1.RunState_RUN_STATE_FAILED || !restFMarked(runs.watch.all(), branch) {
		t.Errorf("After the failed full run %v, the view is not marked.", failed)
	}
	if newest := restFNewest(runs.watch.all(), webv1.ActionRole_ACTION_ROLE_FULL_RUN, branch); newest.GetId() != failed.GetId() {
		t.Errorf("Status shows the full run %v, want the failed one.", newest)
	}
	sprintSevenGit(t, worktree, "rm", "--quiet", "broken")
	sprintNineCommit(t, worktree, "Fix the suite")
	passed := runs.ended(t, f.run(t, &webv1.RunActionRequest{ProjectId: project, Path: restFFull}).GetId())
	all := runs.watch.all()
	if passed.GetState() != webv1.RunState_RUN_STATE_PASSED || restFMarked(all, branch) {
		t.Errorf("After the passed full run %v, the view is still marked.", passed)
	}
	if newest := restFNewest(all, webv1.ActionRole_ACTION_ROLE_CHECK, branch); newest.GetId() != check.GetId() ||
		newest.GetState() != webv1.RunState_RUN_STATE_PASSED {
		t.Errorf("Status shows the check %v, want the passed check %s.", newest, check.GetId())
	}
	if newest := restFNewest(all, webv1.ActionRole_ACTION_ROLE_FULL_RUN, branch); newest.GetId() != passed.GetId() {
		t.Errorf("Status shows the full run %v, want the passed one %s.", newest, passed.GetId())
	}
	byAction := make(map[string]int)
	for _, run := range all {
		byAction[run.GetPath()]++
	}
	if byAction[restFCheck] != 1 || byAction[restFFull] != 2 || len(byAction) != 2 {
		t.Errorf("The runs by action are %v, want one of check.yml and two of full.yml.", byAction)
	}
}

// restFMarked is the website's failed-full-run mark: the newest finished full run on the branch failed.
// A cancelled run says nothing about the product, so the mark looks past it.
func restFMarked(runs []*webv1.ActionRun, branch string) bool {
	finished := slices.DeleteFunc(slices.Clone(runs), func(run *webv1.ActionRun) bool {
		switch run.GetState() {
		case webv1.RunState_RUN_STATE_PASSED, webv1.RunState_RUN_STATE_FAILED, webv1.RunState_RUN_STATE_ERRORED:
			return false
		}
		return true
	})
	last := restFNewest(finished, webv1.ActionRole_ACTION_ROLE_FULL_RUN, branch)
	return last.GetState() == webv1.RunState_RUN_STATE_FAILED
}

// restFNewest is the website's newest run of a role on a branch, which Status shows.
func restFNewest(runs []*webv1.ActionRun, role webv1.ActionRole, branch string) *webv1.ActionRun {
	var newest *webv1.ActionRun
	for _, run := range runs {
		if run.GetRole() != role || run.GetBranch() != branch {
			continue
		}
		if newest == nil || run.GetCreatedAt().AsTime().After(newest.GetCreatedAt().AsTime()) ||
			(run.GetCreatedAt().AsTime().Equal(newest.GetCreatedAt().AsTime()) && run.GetId() > newest.GetId()) {
			newest = run
		}
	}
	return newest
}

// F5. A merge that waits for the owner shows the full run on its head, the newest review's verdict and
// grade, and the size of the change.
//
// The check starts a server, a runner, a repository agent, a lead and a reviewer, so it can take longer
// than 20 seconds on a loaded host; it waits for no limit of the product.
func TestStageTwoRestF5MergeEvidence(t *testing.T) {
	t.Parallel()
	const repositoryGoal, leadGoal = "Merge the reviewed project.", "Build and review the feature."
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	f.approveWorkflow(t, "", f.repositoryID, restFFull)
	call := func(tool, result string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: tool, Result: result, ArgumentsFile: result + "-args"})
	}
	f.setPlan(func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch {
		case start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY:
			config.Turns = [][]sprintSevenAction{{call("merge_project", "merge"), sevenText("the repository agent asked for the merge")}}
		case openingGoal(start) == leadGoal:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Feature", "goal": "Build the feature."}}),
				call("move_sprint", "built"), call("move_sprint", "verified"), call("move_sprint", "reviewed"),
				call("start_review_round", "round"), call("add_tasks", "added"), call("start_worker", "reviewer"),
				sevenText("the lead had the feature reviewed")}}
		case start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER:
			config.Turns = [][]sprintSevenAction{{call("finish_task", "reviewed"), sevenText("the reviewer passed the feature")}}
		}
		return config
	})
	_, _, repositoryStart := f.project(t, repositoryGoal, webv1.ProjectKind_PROJECT_KIND_REPOSITORY, nil)
	project, lead, leadStart := f.project(t, leadGoal, webv1.ProjectKind_PROJECT_KIND_UNSPECIFIED, nil)

	// The product review of the sprint passes with the grade 8.
	f.work.agree(t, project, leadStart)
	sprintID := partThreeAText(f.work.succeeded(t, leadStart, "plan"), "sprint_id")
	for _, move := range [][2]string{{"built", "build"}, {"verified", "verify"}, {"reviewed", "review"}} {
		f.writeArguments(t, leadStart, move[0]+"-args", map[string]any{"sprint_id": sprintID, "to_phase_id": move[1]})
		f.work.succeeded(t, leadStart, move[0])
	}
	f.writeArguments(t, leadStart, "round-args", map[string]any{"sprint_id": sprintID, "kind": "product"})
	f.work.succeeded(t, leadStart, "round")
	f.writeArguments(t, leadStart, "added-args", map[string]any{"sprint_id": sprintID,
		"tasks": []any{partThreeCReviewTask("correctness")}})
	task := partThreeATaskIDs(t, f.work.succeeded(t, leadStart, "added"))["1.1"]
	f.writeArguments(t, leadStart, "reviewer-args", partThreeCStartReviewer(task))
	reviewer := partThreeAText(f.work.succeeded(t, leadStart, "reviewer"), "worker_id")
	reviewerStart, _ := f.startAgentOf(t, reviewer)
	f.writeArguments(t, reviewerStart, "reviewed-args", map[string]any{"task_id": task, "outcome": "complete",
		"summary": f.work.passedProduct(t, project, sprintID, "The feature works."), "verdict": "pass", "grade": 8})
	if state := partThreeAText(f.work.succeeded(t, reviewerStart, "reviewed"), "state"); state != "done" {
		t.Fatalf("The reviewer's finish_task left the review task %q, want done.", state)
	}

	// The lead's change, and the full run that the waiting merge starts on its head.
	worktree := f.worktree(t, lead)
	f.roles(t, project, "", restFFull)
	if err := os.WriteFile(filepath.Join(worktree, "subfolder", "tracked"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	head := s1RepoWriteCommit(t, worktree, "feature.txt", "one\ntwo\nthree\n")
	_, branch := restFHead(t, worktree)
	files, added, deleted := restFNumstat(t, worktree, "main...HEAD")
	if files != 2 || added != 4 || deleted != 1 {
		t.Fatalf("The fixture's change is %d files, +%d and -%d, want 2 files, +4 and -1.", files, added, deleted)
	}
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{ProjectId: project})
	f.writeArguments(t, repositoryStart, "merge-args", map[string]any{"project_id": project})
	if outcome := partThreeAText(f.work.succeeded(t, repositoryStart, "merge"), "outcome"); outcome != "waiting_for_owner" {
		t.Fatalf("merge_project into main answered %q, want waiting_for_owner.", outcome)
	}
	full := runs.wait(t, "the full run of the waiting merge", func(run *webv1.ActionRun) bool {
		return run.GetPath() == restFFull && run.GetCommit() == head
	})
	full = runs.ended(t, full.GetId())
	if full.GetState() != webv1.RunState_RUN_STATE_PASSED || full.GetRole() != webv1.ActionRole_ACTION_ROLE_FULL_RUN || full.GetBranch() != branch {
		t.Errorf("The full run of the waiting merge ended as %v, want passed as the full run of %s.", full, branch)
	}
	if starter, _, trigger := f.starter(t, full.GetId()); starter != "trigger" || trigger != "pull_request" {
		t.Errorf("The server records the full run as started by %s %q, want the trigger pull_request.", starter, trigger)
	}

	evidence := restARPC(t, "read the evidence of the merge", f.actions.GetMergeEvidence, &webv1.GetMergeEvidenceRequest{ProjectId: project})
	if evidence.GetBranch() != branch || evidence.GetHead() != head || evidence.GetTarget() != "main" {
		t.Errorf("The evidence names %s at %s into %s, want %s at %s into main.", evidence.GetBranch(), evidence.GetHead(),
			evidence.GetTarget(), branch, head)
	}
	if evidence.GetFullRun().GetId() != full.GetId() || !evidence.GetFullRunOnHead() ||
		evidence.GetFullRun().GetState() != webv1.RunState_RUN_STATE_PASSED {
		t.Errorf("The evidence shows the full run %v on the head %v, want the passed run %s on the head.",
			evidence.GetFullRun(), evidence.GetFullRunOnHead(), full.GetId())
	}
	if review := evidence.GetReview(); review.GetSprintId() != sprintID || review.GetRound() != 1 || review.GetVerdict() != "pass" ||
		review.GetGrade() != 8 {
		t.Errorf("The evidence shows the review %v, want round 1 of the sprint %s with pass and 8.", review, sprintID)
	}
	if evidence.GetFiles() != files || evidence.GetAdded() != added || evidence.GetDeleted() != deleted {
		t.Errorf("The evidence shows %d files, +%d and -%d, want %d files, +%d and -%d.",
			evidence.GetFiles(), evidence.GetAdded(), evidence.GetDeleted(), files, added, deleted)
	}

	// A newer commit has no full run of its own: the evidence shows the branch's newest one, not on the head.
	newer := s1RepoWriteCommit(t, worktree, "later.txt", "later\n")
	later := restARPC(t, "read the evidence after a newer commit", f.actions.GetMergeEvidence, &webv1.GetMergeEvidenceRequest{ProjectId: project})
	if later.GetHead() != newer || later.GetFullRun().GetId() != full.GetId() || later.GetFullRunOnHead() {
		t.Errorf("After a newer commit the evidence shows the head %s and the full run %v on the head %v, want %s and the earlier run not on the head.",
			later.GetHead(), later.GetFullRun().GetId(), later.GetFullRunOnHead(), newer)
	}
}

// restFNumstat counts the files, added lines and deleted lines of a range, as Git counts them.
func restFNumstat(t *testing.T, checkout, revisions string) (files uint32, added, deleted uint64) {
	t.Helper()
	for _, line := range strings.Split(sprintSevenGit(t, checkout, "diff", "--numstat", revisions), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		files++
		plus, _ := strconv.ParseUint(fields[0], 10, 64)
		minus, _ := strconv.ParseUint(fields[1], 10, 64)
		added += plus
		deleted += minus
	}
	return files, added, deleted
}
