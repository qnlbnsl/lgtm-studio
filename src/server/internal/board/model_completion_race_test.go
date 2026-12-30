package board

import (
	"context"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestFinishTaskAndObservedDriftSerializeWithoutCompletionCredit(t *testing.T) {
	t.Parallel()
	for _, finishFirst := range []bool{true, false} {
		name := "drift-first"
		if finishFirst {
			name = "finish-first"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixtureAt(t, workflow.Migrations(), roles.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations())
			sprint := f.plan(lead, "Completion race")
			id := f.add(sprint.SprintId, &linkv1.TaskSpec{Title: "Build the parser", Brief: "Keep the parser bounded.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "A bounded parser change."})[0].TaskId
			dependent := f.add(sprint.SprintId, build("Use the parser", nil, id))[0].TaskId
			if _, err := f.claim(builder1, &id); err != nil {
				t.Fatal(err)
			}
			policy := boardBuilderPolicy(f)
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
				_, err := f.board.FinishTask(ctx, tx, builder1, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The parser is implemented.", Commit: proto.String(strings.Repeat("a", 40)), TreeId: proto.String(strings.Repeat("c", 40))})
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

func boardBuilderPolicy(f *fixture) *modelpolicy.Service {
	policy := modelpolicy.New(modelpolicy.Options{
		Store: f.db,
		ProcessBinding: func(context.Context, modelpolicy.Querier, string, string, *v1.ModelResolution) error {
			return nil
		},
		Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
			return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{
				MachineID: "m1", SignInID: "account", CredentialRevision: 1, Harness: "codex", RunMode: "acp",
				EligibleMachine: true, SignedIn: true, Authorized: true,
				Models: []md.AdvertisedModel{{
					ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"},
				}},
			}}}, nil
		},
	})
	f.board.SetModelPolicy(policy)
	return policy
}

func verifiedBuilderFixture(t *testing.T, sqlite bool) (*fixture, *modelpolicy.Service, string) {
	t.Helper()
	parts := []store.Migrations{workflow.Migrations(), roles.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations()}
	var f *fixture
	if sqlite {
		f = fixtureOn(t, migrated.OpenSQLite(t), parts...)
	} else {
		f = newFixtureAt(t, parts...)
	}
	sprint := f.plan(lead, "Automatic claim")
	id := f.add(sprint.SprintId, &linkv1.TaskSpec{
		Title: "Build the parser", Brief: "Implement the parser.", Kind: linkv1.TaskKind_TASK_KIND_BUILD,
		Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
		WorkArea:   v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "One component and its checks.",
	})[0].TaskId
	policy := boardBuilderPolicy(f)
	f.write("Start the builder without a task", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE agents SET start_id='start'"); err != nil {
			return err
		}
		r, err := policy.ResolveInTx(ctx, tx, modelpolicy.ResolveRequest{
			Request:  md.Request{ProjectID: "p1", Key: md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}, RunMode: "acp"},
			LaunchID: "start", AssignmentID: "initial",
		})
		if err != nil {
			return err
		}
		if err := policy.BindAssignment(ctx, tx, builder2, "start", r); err != nil {
			return err
		}
		return policy.Observe(ctx, tx, builder2, "start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement})
	})
	return f, policy, id
}

func TestAutomaticClaimBindsTheSelectedTaskOnce(t *testing.T) {
	t.Parallel()
	f, policy, id := verifiedBuilderFixture(t, false)
	claim, err := f.claim(builder2, nil)
	if err != nil {
		t.Fatal(err)
	}
	binding := must(f, "Read the builder's current assignment", func(ctx context.Context, tx *store.Tx) (*v1.ModelContinuationBinding, error) {
		return policy.Binding(ctx, tx, builder2)
	})
	resolution := claim.GetModelResolution()
	if f.task(id).GetHolderAgentId() != builder2 || resolution.GetTaskId() != id ||
		binding.GetAssignmentResolutionId() != resolution.GetId() || binding.GetAssignmentId() != resolution.GetAssignmentId() {
		t.Fatalf("The claim and the saved assignment disagree: %v, %v", resolution, binding)
	}
}

func TestReviewChangesRequireTheOriginalVerifiedAssignment(t *testing.T) {
	t.Parallel()
	for _, db := range []string{"PostgreSQL", "SQLite"} {
		t.Run(db, func(t *testing.T) {
			t.Parallel()
			testReviewChanges(t, db == "SQLite")
		})
	}
}

func testReviewChanges(t *testing.T, sqlite bool) {
	for _, changed := range []bool{false, true} {
		name := "same assignment"
		if changed {
			name = "changed classification"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, policy, id := verifiedBuilderFixture(t, sqlite)
			claim, err := f.claim(builder2, &id)
			if err != nil {
				t.Fatal(err)
			}
			f.finish(builder2, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The parser is ready."})
			reviewID := f.task(id).GetReviewTaskIds()[0]
			f.told = nil
			f.write("Request changes to the completed task", func(ctx context.Context, tx *store.Tx) error {
				if changed {
					if _, err := tx.Exec(ctx, "UPDATE tasks SET classification_revision=classification_revision+1 WHERE id=$1", id); err != nil {
						return err
					}
				}
				review, _, err := readTask(ctx, tx, "p1", reviewID)
				if err != nil {
					return err
				}
				return f.board.settleSubject(ctx, tx, review, Agent{ID: builder1}, &linkv1.FinishTaskRequest{
					Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, Summary: "Handle empty tokens.",
				})
			})
			current, err := call(f, func(ctx context.Context, tx *store.Tx) (*v1.ModelContinuationBinding, error) {
				return policy.Binding(ctx, tx, builder2)
			})
			if changed {
				if !errors.Is(err, modelpolicy.ErrAssignment) || len(f.told) != 0 || f.task(id).State != v1.TaskState_TASK_STATE_BLOCKED {
					t.Fatal("The stale assignment must stay inactive and receive no work.")
				}
				return
			}
			if err != nil || current.GetAssignmentResolutionId() != claim.GetModelResolution().GetId() ||
				len(f.told) != 1 || f.task(id).State != v1.TaskState_TASK_STATE_CLAIMED {
				t.Fatalf("The review did not return the task to its original assignment: %v, %v", current, err)
			}
			f.finish(builder2, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Handled empty tokens."})
		})
	}
}
