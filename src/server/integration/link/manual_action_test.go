package linktest

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The owner reads and approves the very bytes that will be checked in the
// temporary worktree. The approval also covers projects of this repository.
func (f *restFFixture) approveWorkflow(t *testing.T, project, repository, path string) string {
	t.Helper()
	listed := restARPC(t, "review a workflow", f.actions.ListActions, &webv1.ListActionsRequest{
		ProjectId: project, RepositoryId: repository, ReviewPath: path,
	})
	digest := fmt.Sprintf("%x", sha256.Sum256(listed.GetReviewContent()))
	for _, file := range listed.GetActions() {
		if file.GetPath() != path {
			continue
		}
		if len(listed.GetReviewContent()) == 0 || file.GetWorkflowSha256() != digest {
			t.Fatal("The review omitted or changed the workflow contents.")
		}
		if !file.GetApproved() {
			_, err := f.actions.SetActionApproval(t.Context(), s1RepoKeyed(&webv1.SetActionApprovalRequest{
				ProjectId: project, RepositoryId: repository, Path: path, WorkflowSha256: digest, Approved: true,
			}))
			if err != nil {
				t.Fatal(err)
			}
		}
		return digest
	}
	t.Fatalf("The listing omitted %s.", path)
	return ""
}

// Exercise the real manual dispatch, local artifact server and step log reader.
// This fixture uses no remote actions and no account.
func TestManualActionApprovalAndArtifacts(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, false)
	const path = ".github/workflows/manual.yml"
	fixture := filepath.Join("..", "..", "..", "runner", "internal", "actions", "testdata", "manual")
	for name, target := range map[string]string{"check.yml": path, "artifact.py": "artifact.py"} {
		data, err := os.ReadFile(filepath.Join(fixture, name))
		if err != nil {
			t.Fatal(err)
		}
		s1RepoWriteCommit(t, f.checkout, target, string(data))
	}
	req := &webv1.RunActionRequest{RepositoryId: f.repositoryID, Path: path,
		Inputs: map[string]*structpb.Value{"label": structpb.NewStringValue("preview"), "publish": structpb.NewBoolValue(false), "count": structpb.NewNumberValue(3)}}
	refuse := func() {
		t.Helper()
		if _, err := f.actions.RunAction(t.Context(), s1RepoKeyed(req)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("The unapproved workflow returned %v.", err)
		}
	}
	original, err := os.ReadFile(filepath.Join(f.checkout, path))
	if err != nil {
		t.Fatal(err)
	}
	req.WorkflowSha256 = fmt.Sprintf("%x", sha256.Sum256(original))
	refuse()
	approved := f.approveWorkflow(t, "", f.repositoryID, path)
	req.WorkflowSha256 = ""
	refuse()
	req.WorkflowSha256 = approved
	watch := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	res, err := f.actions.RunAction(t.Context(), s1RepoKeyed(req))
	if err != nil {
		t.Fatal(err)
	}
	run := watch.ended(t, res.Msg.GetRun().GetId())
	if run.GetState() != webv1.RunState_RUN_STATE_PASSED || len(run.GetJobs()) != 2 {
		t.Fatalf("The manual run ended as %v.", run)
	}
	for i, want := range []string{"uploaded preview:3:dry", "downloaded preview:3:dry"} {
		if log := f.stepLog(t, run.GetId(), i, 1); !strings.Contains(log, want) {
			t.Errorf("Job %d returned %q.", i, log)
		}
	}
	changed := bytes.Join([][]byte{original, []byte("# A changed file.\n")}, []byte("\n"))
	s1RepoWriteCommit(t, f.checkout, path, string(changed))
	refuse()
	req.WorkflowSha256 = ""
	refuse()
	// Replacing only the working copy cannot authorize the changed commit.
	if err := os.WriteFile(filepath.Join(f.checkout, path), original, 0600); err != nil {
		t.Fatal(err)
	}
	req.WorkflowSha256 = approved
	res, err = f.actions.RunAction(t.Context(), s1RepoKeyed(req))
	if err != nil {
		t.Fatal(err)
	}
	rejected := watch.ended(t, res.Msg.GetRun().GetId())
	if rejected.GetState() != webv1.RunState_RUN_STATE_ERRORED || len(rejected.GetJobs()) != 0 {
		t.Fatalf("The changed commit ran with stale approval. Got %v.", rejected)
	}
}
