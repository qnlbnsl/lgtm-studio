package board

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestFinishTaskAndObservedDriftSerializeWithoutCompletionCredit(t *testing.T) {
	for _, finishFirst := range []bool{true, false} {
		name := "drift-first"
		if finishFirst {
			name = "finish-first"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixtureAt(t, workflow.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations())
			sprint := f.plan(lead, "Completion race")
			id := f.add(sprint.SprintId, &linkv1.TaskSpec{Title: "Build the parser", Brief: "Keep the parser bounded.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "A bounded parser change."})[0].TaskId
			dependent := f.add(sprint.SprintId, build("Use the parser", nil, id))[0].TaskId
			if _, err := f.claim(builder1, &id); err != nil {
				t.Fatal(err)
			}
			policy := modelpolicy.New(modelpolicy.Options{Store: f.db, ProcessBinding: func(context.Context, modelpolicy.Querier, string, string, *v1.ModelResolution) error { return nil }, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
				return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{MachineID: "m1", SignInID: "account", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
			}})
			f.board.SetModelPolicy(policy)
			var r *v1.ModelResolution
			f.write("Bind the verified worker", func(ctx context.Context, tx *store.Tx) error {
				req, err := policy.TaskRequest(ctx, tx, id)
				if err != nil {
					return err
				}
				req.LaunchID = "launch"
				req.AssignmentID = "assignment"
				r, err = policy.ResolveInTx(ctx, tx, req)
				if err != nil {
					return err
				}
				if err = policy.BindAssignment(ctx, tx, builder1, "start", r); err != nil {
					return err
				}
				return policy.Observe(ctx, tx, builder1, "start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement})
			})
			finish := func(ctx context.Context, tx *store.Tx) error {
				_, err := f.board.FinishTask(ctx, tx, builder1, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The parser is implemented."})
				return err
			}
			drift := func(ctx context.Context, tx *store.Tx) error {
				o := &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: r.Placement}
				o.Selection.ModelId = "gpt-6-luna"
				o.Selection.CanonicalModel = "gpt-6-luna"
				return policy.Observe(ctx, tx, builder1, "start", o)
			}
			first, second := finish, drift
			if !finishFirst {
				first, second = drift, finish
			}
			locked, release, secondStarted := make(chan struct{}), make(chan struct{}), make(chan struct{})
			firstResult, secondResult := make(chan error, 1), make(chan error, 1)
			go func() {
				firstResult <- f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					if err := modelpolicy.Lock(ctx, tx); err != nil {
						return err
					}
					close(locked)
					<-release
					return first(ctx, tx)
				})
			}()
			<-locked
			go func() { close(secondStarted); secondResult <- f.db.Write(t.Context(), second) }()
			<-secondStarted
			close(release)
			if err := <-firstResult; err != nil {
				t.Fatalf("first operation: %v", err)
			}
			secondErr := <-secondResult
			if finishFirst && secondErr != nil || !finishFirst && secondErr == nil {
				t.Fatalf("second operation: %#v", secondErr)
			}
			if f.task(dependent).State != v1.TaskState_TASK_STATE_BLOCKED {
				t.Fatal("a queued dependent retained completion eligibility")
			}
			got := f.task(id)
			if got.State != v1.TaskState_TASK_STATE_BLOCKED || got.GetOutcome() != v1.TaskOutcome_TASK_OUTCOME_UNSPECIFIED {
				t.Fatalf("the race retained completion credit: %v", got)
			}
		})
	}
}
