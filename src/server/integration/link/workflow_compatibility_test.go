package linktest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/structpb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// This check starts a paired server and runner and downloads the published artifact actions.
func TestWorkflowCompatibilityAcrossTheLink(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, false)
	const file = ".github/workflows/compatibility.yml"
	workflow, err := os.ReadFile(filepath.Join("..", "..", "..", "runner", "internal", "actions", "testdata", "compatibility", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s1RepoWriteCommit(t, f.checkout, file, string(workflow))
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	first := f.run(t, &webv1.RunActionRequest{
		RepositoryId: f.repositoryID, Path: file,
		Inputs: map[string]*structpb.Value{
			"mode": structpb.NewStringValue("quick"), "publish": structpb.NewBoolValue(true), "count": structpb.NewNumberValue(3),
		},
	})
	ended := runs.ended(t, first.GetId())
	if ended.GetState() != webv1.RunState_RUN_STATE_PASSED || ended.GetAttempt() != 1 || len(ended.GetJobs()) != 28 ||
		ended.GetName() != "CI for "+ended.GetBranch()+" (quick)" {
		t.Fatalf("run ended in %s with reason %q, %d jobs and name %q", ended.GetState(), ended.GetReason(), len(ended.GetJobs()), ended.GetName())
	}
	var expanded int
	for i, job := range ended.GetJobs() {
		if job.GetId() != "dynamic" {
			continue
		}
		expanded++
		log := f.stepLog(t, first.GetId(), i, 0)
		for _, expected := range []string{"event=workflow_dispatch", "mode=quick", "publish=true", "count=3"} {
			if !strings.Contains(log, expected) {
				t.Errorf("job %s is missing %q in %q", job.GetName(), expected, log)
			}
		}
		if strings.Contains(log, "shard=alpha") == strings.Contains(log, "shard=beta") {
			t.Errorf("job %s has mixed or missing shard output: %q", job.GetName(), log)
		}
	}
	if expanded != 2 {
		t.Fatalf("run reported %d expanded jobs, want 2", expanded)
	}
}
