package linktest

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The repository agent's run is its first, after the owner approved the repository workflow. The
// server lists the agent's checkout before it stores the run, so the run carries the file's name
// and its manual event, workflow_dispatch; the second rehearsal of the move found such a run named
// after the file's base name, with no event.
//
// The paired check uses the stand-in harness and the pinned action runner. It can take longer
// than 20 seconds on a loaded host because it starts the server and runner.
func TestRepositoryAgentStartsAndReadsActionRun(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, true)
	f.approveWorkflow(t, "", f.repositoryID, restFCheck)
	f.setPlan(func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{
			sevenCall(sprintSevenCall{Tool: "run_action", Result: "repository-action", ArgumentsFile: "start-action"}),
			sevenCall(sprintSevenCall{Tool: "read_action_run", Result: "read-repository-action", ArgumentsFile: "read-action"}),
			sevenText("The repository action is running."),
		}}
		return config
	})
	_, agent, start := f.project(t, "Run the repository check.", webv1.ProjectKind_PROJECT_KIND_REPOSITORY, nil)
	head, branch := restFHead(t, f.checkout)
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	f.writeArguments(t, start, "start-action", map[string]any{"path": restFCheck, "commit": head, "inputs": map[string]any{"hold": true}})
	id := partThreeAText(f.work.succeeded(t, start, "repository-action"), "run_id")
	running := runs.wait(t, "the repository run to start its tests", func(run *webv1.ActionRun) bool {
		return run.GetId() == id && len(run.GetJobs()) == 1 && len(run.GetJobs()[0].GetSteps()) == 3 &&
			run.GetJobs()[0].GetSteps()[1].GetState() == webv1.RunState_RUN_STATE_RUNNING
	})
	if running.GetRepositoryId() != f.repositoryID || running.GetProjectId() != "" ||
		running.GetCommit() != head || running.GetBranch() != branch || running.GetName() != "Check" {
		t.Fatalf("The repository watch returned %v, want the run named Check.", running)
	}
	var eventName string
	if err := f.db.QueryRow(t.Context(), "SELECT event_name FROM action_runs WHERE id = $1", id).Scan(&eventName); err != nil ||
		eventName != "workflow_dispatch" {
		t.Fatalf("The agent's run has the event %q (%v), want workflow_dispatch.", eventName, err)
	}
	if starter, caller, _ := f.starter(t, id); starter != "agent" || caller != agent {
		t.Fatalf("The run was started by %s %q, want agent %q.", starter, caller, agent)
	}
	f.waitLog(t, id, 0, 1, "first line on "+head)
	f.writeArguments(t, start, "read-action", map[string]any{"run_id": id, "job": 0, "step": 1})
	progress := f.work.succeeded(t, start, "read-repository-action")
	log, _ := progress["log"].(map[string]any)
	if progress["state"] != "running" || !strings.Contains(partThreeAText(log, "text"), "first line on "+head) {
		t.Fatalf("The running action returned %v.", progress)
	}
	var receipts int
	if err := f.db.QueryRow(t.Context(), "SELECT count(*) FROM tool_call_receipts WHERE agent_id = $1 AND start_id = $2", agent, start).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("The start stored %d receipts, want only the mutation receipt (%v).", receipts, err)
	}
	f.release(t, id)
	if ended := runs.ended(t, id); ended.GetState() != webv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("The repository run ended as %v.", ended)
	}
}
