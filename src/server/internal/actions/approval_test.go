package actions

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (f *fixture) setApproval(key, digest string, allow bool) error {
	req := connect.NewRequest(&webv1.SetActionApprovalRequest{
		RepositoryId: "r1", Path: checkYml, WorkflowSha256: digest, Approved: allow,
	})
	req.Header().Set(store.RequestKeyHeader, key)
	_, err := f.part.SetActionApproval(f.t.Context(), req)
	return err
}

func TestRunRequiresTheSelectedWorkflowEvenWhenApproved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pl := place{projectID: "p1"}
	f.list(pl)
	for name, digest := range map[string]string{"missing": "", "malformed": "abc", "stale": strings.Repeat("b", 64)} {
		req := connect.NewRequest(&webv1.RunActionRequest{ProjectId: "p1", Path: checkYml, WorkflowSha256: digest})
		req.Header().Set(store.RequestKeyHeader, name)
		if _, err := f.part.RunAction(t.Context(), req); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("%s digest returned %v", name, err)
		}
	}
	if len(f.runs(pl)) != 0 || len(runActions(f.link.sent())) != 0 {
		t.Fatal("An unbound run was queued or dispatched")
	}
}

func TestWithdrawalStopsQueuedAndAutomaticRuns(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pl := place{projectID: "p1"}
	f.list(pl)
	f.list(place{repositoryID: "r1"})
	run := f.run("p1", checkYml)
	f.step(f.setApproval("withdraw", fixtureDigest, false))
	f.step(f.part.dispatch(t.Context()))
	if got := f.one(run.GetId()); got.GetState() != webv1.RunState_RUN_STATE_ERRORED || got.GetReason() != errApproval.Error() {
		t.Fatalf("Queued run after withdrawal = %v", got)
	}
	if err := f.setApproval("stale", strings.Repeat("b", 64), true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Approval of an unlisted revision returned %v", err)
	}
	reply, err := f.startAgentRun(&linkv1.RunActionRequest{Path: checkYml, Commit: headTwo})
	if err != nil || reply.GetRefusal().GetSentence() != errApproval.Error() {
		t.Fatalf("Agent received %v, %v", reply, err)
	}
	f.step(f.part.fireOnce(t.Context(), "push:unapproved", pl, "push", "work", headOne))
	if len(f.runs(pl)) != 1 || len(runActions(f.link.sent())) != 0 {
		t.Fatal("A withdrawn workflow ran or created a new run")
	}
	f.step(f.setApproval("resume", fixtureDigest, true))
	f.step(f.setApproval("resume2", fixtureDigest, true))
	if len(f.link.notices) != 1 || !strings.Contains(f.link.notices[0], worker+" The owner approved workflow") {
		t.Fatal(f.link.notices)
	}
}

func TestDeliveryRequiresCurrentApprovalOfTheQueuedRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.list(place{projectID: "p1"})
	f.list(place{repositoryID: "r1"})
	f.run("p1", checkYml)
	f.step(f.part.dispatch(t.Context()))
	sent := runActions(f.link.sent())
	if len(sent) != 1 || sent[0].GetWorkflowSha256() != fixtureDigest {
		t.Fatalf("Queued commands = %v", sent)
	}
	check := func(want bool) {
		t.Helper()
		f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			got, err := CheckCommandWorkflow(ctx, tx, desk, sent[0])
			if err == nil && got != want {
				t.Errorf("Delivery allowed = %v, want %v", got, want)
			}
			return err
		}))
	}
	check(true)
	f.step(f.setApproval("withdraw", fixtureDigest, false))
	check(false)
	f.step(f.setApproval("restore", fixtureDigest, true))
	f.step(f.setApproval("withdraw", fixtureDigest, false)) // A replay cannot undo the newer decision.
	check(true)
	other := strings.Repeat("b", 64)
	f.link.files = []*linkv1.ActionFile{{Path: checkYml, WorkflowSha256: other, Name: "Changed check"}}
	f.list(place{repositoryID: "r1"})
	f.step(f.setApproval("replace", other, true))
	check(false)
}
