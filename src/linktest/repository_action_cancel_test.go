package linktest

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestCancelRepositoryActionStopsRunningJob(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, false)
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	slow := f.run(t, &webv1.RunActionRequest{RepositoryId: f.repositoryID, Path: restFSlow})
	runs.wait(t, "the repository step to run", func(run *webv1.ActionRun) bool {
		return run.GetId() == slow.GetId() && len(run.GetJobs()) == 1 &&
			run.GetJobs()[0].GetSteps()[0].GetState() == webv1.RunState_RUN_STATE_RUNNING
	})
	shell := f.waitForProcess(t, slow.GetId(), "shell")
	child := f.waitForProcess(t, slow.GetId(), "child")

	if _, err := f.actions.CancelActionRun(t.Context(), s1RepoKeyed(&webv1.CancelActionRunRequest{RunId: slow.GetId()})); err != nil {
		t.Fatalf("CancelActionRun failed: %v", err)
	}
	ended := runs.ended(t, slow.GetId())
	if ended.GetState() != webv1.RunState_RUN_STATE_CANCELLED || ended.GetJobs()[0].GetState() != webv1.RunState_RUN_STATE_CANCELLED {
		t.Fatalf("The run and its running job should end cancelled, got %v.", ended)
	}
	shell()
	child()
}
