package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestWorkflowCompatibilityQueuesCancelsAndRetries(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pl := place{repositoryID: "r1"}
	files := []*linkv1.ActionFile{
		{Path: buildYml, WorkflowSha256: fixtureDigest, Name: "Build", ManualEvent: "workflow_dispatch",
			RunName:          "Build ${{ inputs.mode || 'full' }} on ${{ github.ref_name }}",
			ConcurrencyGroup: "${{ format('CI-{0}', github.ref) }}", CancelInProgress: "true"},
		{Path: checkYml, WorkflowSha256: fixtureDigest, Name: "Retry", TriggerLines: []string{
			"workflow_run:", "  workflows: [Build]", "  types: [completed]", "  branches: [main]",
		}},
	}
	add := func() (string, error) {
		var id string
		err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if err := keepListing(ctx, tx, pl, files, f.now); err != nil {
				return err
			}
			where, err := resolvePlace(ctx, tx, pl)
			if err != nil {
				return err
			}
			id, err = createRun(ctx, tx, newRun{where: where, path: buildYml, name: "Build",
				commit: headOne, starter: starterOwner, inputs: map[string]any{"mode": "quick", "publish": true, "count": 3}})
			return err
		})
		return id, err
	}
	first, err := add()
	f.step(err)
	f.step(f.part.dispatch(t.Context()))
	middle, err := add()
	f.step(err)
	newest, err := add()
	f.step(err)
	f.step(f.part.dispatch(t.Context()))
	if got := f.one(middle).GetState(); got != lgtmv1.RunState_RUN_STATE_CANCELLED {
		t.Fatalf("queued run state = %s", got)
	}
	sent := f.link.sent()
	if len(sent) != 2 || sent[1].command.GetCancelActionRun().GetRunId() != first {
		t.Fatalf("sent commands = %v, want the first run and its cancellation", sent)
	}
	end := func(id string, outcome linkv1.RunState) {
		f.report(laptop, &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
			RunId: id, Outcome: outcome,
		}}}, f.part.runEnded)
	}
	end(first, linkv1.RunState_RUN_STATE_CANCELLED)
	f.step(f.part.dispatch(t.Context()))
	if run := f.one(newest); run.GetName() != "Build quick on main" || run.GetAttempt() != 1 {
		t.Fatalf("new run = %v", run)
	}
	cmd := f.link.sent()[2].command.GetRunAction()
	var event struct {
		Inputs map[string]any
		Ref    string
	}
	if err := json.Unmarshal(cmd.GetEventPayload(), &event); err != nil {
		t.Fatal(err)
	}
	if cmd.GetRunId() != newest || cmd.GetEventName() != "workflow_dispatch" || cmd.GetFolderId() != "f1" ||
		event.Ref != "refs/heads/main" || event.Inputs["publish"] != true || event.Inputs["count"] != float64(3) {
		t.Fatalf("command and dispatch data = %v, %+v", cmd, event)
	}
	end(newest, linkv1.RunState_RUN_STATE_FAILED)
	end(newest, linkv1.RunState_RUN_STATE_FAILED)
	runs := f.runs(pl)
	if len(runs) != 4 || runs[0].GetAttempt() != 2 || runs[0].GetCommit() != headOne ||
		runs[0].GetState() != lgtmv1.RunState_RUN_STATE_QUEUED || runs[0].GetRetryOfRunId() != newest || runs[1].RetryOfRunId != nil {
		t.Fatalf("runs after failure = %v", runs)
	}
	end(runs[0].GetId(), linkv1.RunState_RUN_STATE_FAILED)
	if got := len(f.runs(pl)); got != 4 {
		t.Fatalf("failed retry left %d runs, want 4", got)
	}
}

func TestWorkflowCompatibilityCarriesPullRequestChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pl := place{projectID: "p1"}
	f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return keepListing(ctx, tx, pl, []*linkv1.ActionFile{{
			Path: checkYml, WorkflowSha256: fixtureDigest, Name: "Check", TriggerLines: []string{"pull_request:", "  types: [opened, synchronize, reopened]"},
		}}, f.now)
	}))
	for index, commit := range []string{headOne, headTwo, headTwo} {
		key := fmt.Sprintf("pull_request:p1:%d", index)
		f.step(f.part.fireOnce(t.Context(), key, pl, "pull_request", "main", commit))
	}
	runs := f.runs(pl)
	if len(runs) != 3 {
		t.Fatalf("pull request runs = %v", runs)
	}
	for index, want := range []string{"reopened", "synchronize", "opened"} {
		f.step(f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var eventName string
			var payload []byte
			if err := tx.QueryRow(ctx, "SELECT event_name, event_payload FROM action_runs WHERE id = $1", runs[index].GetId()).Scan(&eventName, &payload); err != nil {
				return err
			}
			var event struct {
				Action      string
				PullRequest struct{ Head, Base struct{ Ref, SHA string } } `json:"pull_request"`
			}
			if err := json.Unmarshal(payload, &event); err != nil {
				return err
			}
			if eventName != "pull_request" || event.Action != want || event.PullRequest.Base.Ref != "main" ||
				event.PullRequest.Head.Ref != "lgtm/shop" || event.PullRequest.Head.SHA != runs[index].GetCommit() {
				t.Errorf("want pull request %s with head and base, got %s %+v", want, eventName, event)
			}
			return nil
		}))
	}
}
