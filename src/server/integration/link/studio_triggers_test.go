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

func TestStudioTriggerRestoreAndMerge(t *testing.T) {
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	const file = ".github/workflows/studio.yml"
	const body = `name: Studio
on:
  pull_request:
  repository_dispatch:
    types: ["studio:merge_finished"]
jobs:
  check:
    if: github.event.action == 'studio:merge_finished'
    runs-on: ubuntu-latest
    steps:
      - run: echo "local ${{ github.event_name }} ${{ github.event.action }}"
`
	source := s1RepoWriteCommit(t, f.checkout, file, body)
	if err := os.MkdirAll(filepath.Join(f.checkout, ".lgtm"), 0755); err != nil {
		t.Fatal(err)
	}
	s1RepoWriteCommit(t, f.checkout, ".lgtm/studio.json", fmt.Sprintf(`{"version":1,"source":"%s","summary":"Fixture","actionTriggers":[{"event":"studio:task_completed","workflow":".github/workflows/old.yml"}]}`, source))
	scan := func() *web.RepositorySetupResponse {
		return restARPC(t, "scan the setup", f.files.RepositorySetup, &web.RepositorySetupRequest{Checkout: f.main})
	}
	update := func(action string, allow bool, items ...*web.StudioActionTrigger) {
		inv := scan().Inventory
		_, err := f.files.RepositorySetup(t.Context(), s1RepoKeyed(&web.RepositorySetupRequest{Checkout: f.main, Head: inv.Head, ExpectedBranch: &inv.Branch, Action: action, ActionTriggers: items}))
		if (err == nil) != allow {
			t.Fatalf("%s on %s: %v", action, inv.Branch, err)
		}
	}
	// The scan applies the committed setup by itself, and a restore after it changes nothing.
	if first := scan(); first.State != "ready" || first.Commit == "" || first.SetupProblem != "" {
		t.Fatal(first)
	}
	update("restore", true)
	got := scan()
	if !got.MainCheckout || len(got.ApprovedTriggers) != 0 || len(got.Inventory.ActionTriggers) != 1 {
		t.Fatal(got)
	}
	update("approve_trigger", false, got.Inventory.ActionTriggers[0])
	mapping := &web.StudioActionTrigger{Event: "studio:merge_finished", Workflow: file}
	update("save_triggers", true, mapping)
	update("approve_trigger", false, mapping)
	f.approveWorkflow(t, "", f.repositoryID, file)
	sprintSevenGit(t, f.checkout, "switch", "-c", "feature")
	update("approve_trigger", false, mapping)
	sprintSevenGit(t, f.checkout, "switch", got.Inventory.Branch)
	update("approve_trigger", true, mapping)
	if got := scan(); len(got.ApprovedTriggers) != 1 || got.ApprovedTriggers[0].Revision != got.Inventory.Head {
		t.Fatal(got)
	}
	sprintSevenGit(t, f.checkout, "switch", "feature")
	if approvals := scan().ApprovedTriggers; len(approvals) != 1 || approvals[0].SetupChanged {
		t.Error("Feature branch hid the active approval")
	}
	update("withdraw_trigger", true, mapping)
	sprintSevenGit(t, f.checkout, "switch", got.Inventory.Branch)
	update("approve_trigger", true, mapping)
	dirty := filepath.Join(f.checkout, "dirty.txt")
	if err := os.WriteFile(dirty, []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	update("withdraw_trigger", true, mapping)
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	if len(scan().ApprovedTriggers) != 0 {
		t.Fatal("withdrawal left the mapping enabled")
	}
	update("approve_trigger", true, mapping)
	// Withdrawal must not depend on a matching setup blob or checkout head.
	s1RepoWriteCommit(t, f.checkout, ".lgtm/studio.json", fmt.Sprintf(`{"version":1,"source":"%s","summary":"Updated","actionTriggers":[{"event":"studio:merge_finished","workflow":"%s"}]}`, source, file))
	if approvals := scan().ApprovedTriggers; len(approvals) != 1 || !approvals[0].SetupChanged {
		t.Fatal("external edit hid or kept an active approval")
	}
	if _, err := f.files.RepositorySetup(t.Context(), s1RepoKeyed(&web.RepositorySetupRequest{Checkout: f.main, Action: "withdraw_trigger", ActionTriggers: []*web.StudioActionTrigger{mapping}})); err != nil {
		t.Fatal(err)
	}
	if len(scan().ApprovedTriggers) != 0 {
		t.Fatal("external edit prevented withdrawal")
	}
	update("approve_trigger", true, mapping)
	sprintSevenGit(t, f.checkout, "branch", "-f", "work", "HEAD")
	f.setPlan(func(_ int, id string, start *link.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if start.GetToolSet() == link.AgentToolSet_AGENT_TOOL_SET_REPOSITORY {
			config.Turns = [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "merge_project", Result: "merge", ArgumentsFile: "merge-args"}), sevenCall(sprintSevenCall{Tool: "merge_project", Result: "second", ArgumentsFile: "second-args"}), sevenText("merged")}}
		}
		return config
	})
	_, _, start := f.project(t, "Merge the project.", web.ProjectKind_PROJECT_KIND_REPOSITORY, nil)
	target := "work"
	project, lead, _ := f.project(t, "Finish the work.", web.ProjectKind_PROJECT_KIND_UNSPECIFIED, &target)
	s1RepoWriteCommit(t, f.worktree(t, lead), "new.txt", "done")
	runs := f.watchRuns(t, &web.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	f.writeArguments(t, start, "merge-args", map[string]any{"project_id": project})
	f.work.succeeded(t, start, "merge")
	run := runs.wait(t, "a Studio dispatch", func(r *web.ActionRun) bool { return r.Path == file })
	if end := runs.ended(t, run.Id); end.State != web.RunState_RUN_STATE_PASSED || end.Commit != sprintSevenGit(t, f.checkout, "rev-parse", "work") {
		t.Fatal(end)
	}
	if log := f.stepLog(t, run.Id, 0, 0); !strings.Contains(log, "local repository_dispatch studio:merge_finished") {
		t.Fatal(log)
	}
	if len(runs.watch.all()) != 1 {
		t.Fatal("duplicate dispatch")
	}
	// Editing the setup with Git must prevent even the creation of a run.
	s1RepoWriteCommit(t, f.checkout, ".lgtm/studio.json", fmt.Sprintf(`{"version":1,"source":"%s","summary":"Updated"}`, source))
	second, secondLead, _ := f.project(t, "Another change.", web.ProjectKind_PROJECT_KIND_UNSPECIFIED, &target)
	s1RepoWriteCommit(t, f.worktree(t, secondLead), "second.txt", "done")
	f.writeArguments(t, start, "second-args", map[string]any{"project_id": second})
	f.work.succeeded(t, start, "second")
	waitFor(t, restFRunWait, "the removed approval to be retired", func() bool {
		return scalar[int64](t, f.db, "SELECT count(*) FROM studio_action_triggers") == 0
	})
	if n := scalar[int64](t, f.db, "SELECT count(*) FROM action_runs"); n != 1 {
		t.Fatalf("removed mapping queued a run, total %d", n)
	}
	update("save_triggers", true, mapping)
	update("approve_trigger", true, mapping)
	// Recover an old waiting delivery with the runner connected. The same
	// watch the Actions page uses must show the expiry without starting it.
	execute(t, f.db, `INSERT INTO action_triggers(key,event_commit,handled_at)
 VALUES('studio:merge_finished:expired',$1,clock_timestamp()-interval '25 hours')`, source)
	execute(t, f.db, `INSERT INTO studio_deliveries(event_key,subscription_id,project_id)
 SELECT 'studio:merge_finished:expired',id,$1 FROM studio_action_triggers WHERE repository_id=$2`, project, f.repositoryID)
	expired := runs.wait(t, "the expired Studio event", func(r *web.ActionRun) bool { return r.Path == file && r.Id != run.Id })
	if expired.State != web.RunState_RUN_STATE_SKIPPED || !strings.Contains(expired.Reason, "24 hours") || expired.StartedAt != nil || expired.EndedAt == nil || expired.Commit != source {
		t.Fatal(expired)
	}
	update("save_triggers", true)
	if got := scan(); len(got.Inventory.ActionTriggers)+len(got.ApprovedTriggers) != 0 {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(filepath.Join(f.checkout, file)); err != nil || string(data) != body {
		t.Fatal("workflow changed", err)
	}
}

func TestStudioRestoreStopsRunner(t *testing.T) {
	restFRequireRunner(t)
	f := newRestFFixture(t, false)
	slow := f.run(t, &web.RunActionRequest{RepositoryId: f.repositoryID, Path: restFSlow})
	child := f.waitForProcess(t, slow.Id, "child")
	shell := f.waitForProcess(t, slow.Id, "shell")
	// Force the same startup check used after a database replacement.
	execute(t, openObserver(t, f.server), "UPDATE action_database SET identity_key='restored'")
	f.server.Restart(t)
	waitForClient(t, f.page, f.id, web.RunnerState_RUNNER_STATE_ONLINE)
	f.waitService(t)
	runs := f.watchRuns(t, &web.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	next := f.run(t, &web.RunActionRequest{RepositoryId: f.repositoryID, Path: restFCheck})
	if old := runs.ended(t, slow.Id); old.State != web.RunState_RUN_STATE_CANCELLED || !strings.Contains(old.Reason, "restored") {
		t.Fatal(old)
	}
	if end := runs.ended(t, next.Id); end.State != web.RunState_RUN_STATE_PASSED {
		t.Fatal(end)
	}
	child()
	shell()
}
