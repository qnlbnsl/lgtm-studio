package modelpolicy

import (
	"context"
	"errors"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestGrantConsumptionIsScopedAtomicAndChecksCurrentAuthority(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	reviewTasks(t, db)
	granted := reviewGrant(t, s, db)
	s.SetAppliedNote(func(ctx context.Context, tx *store.Tx, g *v1.ModelOverrideGrant, r *v1.ModelResolution) error {
		return s.SaveThreadNote(ctx, tx, "thread", 1, &v1.ThreadNote{ModelGrant: g, ModelResolution: r})
	})
	allowed := false
	s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error {
		if !allowed {
			return denied
		}
		return nil
	}
	run := reviewStart(t, s, db, "launch")
	consume := func(r ResolveRequest, rollback bool) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := s.ResolveGranted(ctx, tx, r, granted, "work")
			if err == nil && rollback {
				return ErrAssignment
			}
			return err
		})
	}
	if consume(run, false) == nil {
		t.Fatal("revoked permission consumed a grant")
	}
	allowed = true
	wrong := run
	wrong.TaskID = "other-review"
	if consume(wrong, false) == nil {
		t.Fatal("grant moved to another task")
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE tasks SET classification_revision=2 WHERE id='review'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := consume(reviewStart(t, s, db, "launch"), false); !errors.Is(err, ErrReviewChanged) {
		t.Fatalf("A grant for changed task boundaries returned %v.", err)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE tasks SET classification_revision=1 WHERE id='review'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if consume(run, true) == nil {
		t.Fatal("test rollback failed")
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var clean bool
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM model_policy_resolutions WHERE launch_id<>'author')=0 AND (SELECT count(*) FROM model_policy_thread_notes)=0 AND (SELECT consumed_resolution_id IS NULL FROM model_policy_grants WHERE id=$1)`, granted).Scan(&clean); err != nil {
			return err
		}
		if !clean {
			t.Fatal("A rolled-back launch retained grant consumption, its resolution or its applied note.")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := consume(run, false); err != nil {
		t.Fatal(err)
	}
	if err := consume(run, false); err != nil {
		t.Fatalf("original start replay: %v", err)
	}
	next := run
	next.LaunchID = "new-launch"
	if consume(next, false) == nil {
		t.Fatal("grant authorized another launch")
	}
	allowed = false
	if consume(run, false) == nil {
		t.Fatal("replay disclosed a resolution after permission loss")
	}
}

// A grant exists only for a review that can still start.
func TestReviewGrantNeedsAnOpenReviewOfTheProject(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	reviewTasks(t, db)
	for _, task := range []struct{ project, id string }{{"project", "build"}, {"project", "closed"}, {"other", "review"}, {"project", "missing"}} {
		err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := s.PermitReview(ctx, tx, ReviewAsk{Project: task.project, Task: task.id}, "work")
			return err
		})
		if !errors.Is(err, ErrAssignment) {
			t.Fatalf("The grant for task %s of project %s returned %v.", task.id, task.project, err)
		}
	}
}

// The owner allows one version of the work and one reviewer. A change of either after the question
// or after the answer ends the permission, and the grant stays unused.
func TestReviewGrantHoldsTheWorkAndTheReviewer(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"work", "model", "effort", "account"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			s, db := fixture(t)
			model, effort, account := "gpt-6.1-sol", []string{"medium", "high"}, "local"
			s.options.Inventory = func(context.Context, Querier) (Inventory, error) {
				return Inventory{Revision: "snapshot", Placements: []md.Placement{{
					MachineID: "machine", SignInID: account, CredentialRevision: 1, Harness: "codex", RunMode: "acp", InventoryRevision: "snapshot",
					EligibleMachine: true, SignedIn: true, Authorized: true,
					Models: []md.AdvertisedModel{{ModelID: model, Canonical: model, Efforts: effort, Tiers: []string{"standard"}}},
				}}}, nil
			}
			s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error { return nil }
			reviewTasks(t, db)
			ask := reviewAsk(t, s, db)
			granted := reviewGrant(t, s, db)
			run, work := reviewStart(t, s, db, "launch"), "work"
			switch change {
			case "work":
				work = "other work"
			case "model":
				model = "gpt-6-astra"
			case "effort":
				effort = []string{"low"}
			case "account":
				account = "second"
			}
			use := func(work string) error {
				return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					_, err := s.ResolveGranted(ctx, tx, run, granted, work)
					return err
				})
			}
			if err := use(work); !errors.Is(err, ErrReviewChanged) && !errors.Is(err, ErrAssignment) {
				t.Fatalf("A start after a change of the %s returned %v.", change, err)
			}
			err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := s.GrantSameVendorReview(ctx, tx, ask, work, "request")
				return err
			})
			if !errors.Is(err, ErrReviewChanged) && !errors.Is(err, ErrAssignment) {
				t.Fatalf("An acceptance after a change of the %s returned %v.", change, err)
			}
			model, effort, account = "gpt-6.1-sol", []string{"medium", "high"}, "local"
			if err := use("work"); err != nil {
				t.Fatalf("The refused start used the grant: %v", err)
			}
		})
	}
}

// The permission for the review of a round holds the commit of the question. A question about another
// commit gives no permission, and the start gets the commit back.
func TestReviewGrantHoldsTheCommit(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error { return nil }
	reviewTasks(t, db)
	ask, run := reviewAsk(t, s, db), reviewStart(t, s, db, "launch")
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		ask.Commit = "first"
		if ask.Permission, err = s.PermitReview(ctx, tx, ask, "work"); err != nil {
			return err
		}
		moved := ask
		moved.Commit = "second"
		if _, err := s.GrantSameVendorReview(ctx, tx, moved, "work", "request"); !errors.Is(err, ErrReviewChanged) {
			t.Errorf("A permission for another commit returned %v.", err)
		}
		id, err := s.GrantSameVendorReview(ctx, tx, ask, "work", "request")
		if err != nil {
			return err
		}
		if _, err := s.ResolveGranted(ctx, tx, run, id, "work"); err != nil {
			return err
		}
		if commit, err := GrantedCommit(ctx, tx, id); err != nil || commit != "first" {
			t.Errorf("The start gets the commit %q (%v).", commit, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Two starts at the same time with one grant give one reviewer.
func TestReviewGrantStartsOneReviewer(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error { return nil }
	reviewTasks(t, db)
	granted := reviewGrant(t, s, db)
	done := make(chan error, 2)
	for _, launch := range []string{"first", "second"} {
		run := reviewStart(t, s, db, launch)
		go func() {
			done <- db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := s.ResolveGranted(ctx, tx, run, granted, "work")
				return err
			})
		}()
	}
	if first, second := <-done, <-done; (first == nil) == (second == nil) {
		t.Fatalf("Two starts with one grant returned %v and %v.", first, second)
	}
}

func reviewTasks(t *testing.T, db *store.Store) {
	t.Helper()
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text,kind integer,complexity integer DEFAULT 2,work_area integer DEFAULT 4,required_capabilities integer[] DEFAULT '{}',complexity_reason text DEFAULT 'A bounded change.',classification_revision bigint NOT NULL DEFAULT 1,tests_task_id text,paired_build_task_id text,subject_task_id text,series_id text,round integer,files text[] DEFAULT '{}',whole_flow_review boolean DEFAULT false,read_only_boundary boolean DEFAULT false,state text NOT NULL DEFAULT 'queued');
INSERT INTO tasks(id,project_id,kind,subject_task_id) VALUES('subject','project',1,NULL),('review','project',3,'subject'),('other-review','project',3,'subject'),('build','project',1,NULL);
INSERT INTO tasks(id,project_id,kind,subject_task_id,state) VALUES('closed','project',3,'subject','done')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// reviewStart is the start of a reviewer for the review task. Its first use binds the author.
func reviewStart(t *testing.T, s *Service, db *store.Store, launch string) ResolveRequest {
	t.Helper()
	var run ResolveRequest
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := bindAuthor(ctx, tx, s); err != nil {
			return err
		}
		var err error
		run, err = s.TaskRequest(ctx, tx, "review")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	run.Request.RunMode, run.Request.TargetMachine, run.AssignmentID, run.LaunchID = "acp", "machine", launch, launch
	return run
}

func bindAuthor(ctx context.Context, tx *store.Tx, s *Service) error {
	var bound bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM model_policy_assignments WHERE task_id='subject')").Scan(&bound); err != nil || bound {
		return err
	}
	r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}, RunMode: "acp"}, TaskID: "subject", LaunchID: "author", AssignmentID: "author"})
	if err != nil {
		return err
	}
	if err = s.BindAssignment(ctx, tx, "author", "author-start", r); err != nil {
		return err
	}
	return s.Observe(ctx, tx, "author", "author-start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)})
}

// reviewAsk is the lead's question for the review task.
func reviewAsk(t *testing.T, s *Service, db *store.Store) ReviewAsk {
	t.Helper()
	ask := ReviewAsk{Lead: "lead", Project: "project", Task: "review"}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := bindAuthor(ctx, tx, s); err != nil {
			return err
		}
		var err error
		ask.Permission, err = s.PermitReview(ctx, tx, ask, "work")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ask
}

func reviewGrant(t *testing.T, s *Service, db *store.Store) string {
	t.Helper()
	ask := reviewAsk(t, s, db)
	var id string
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		id, err = s.GrantSameVendorReview(ctx, tx, ask, "work", "request")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestReviewSameVendorOnlyGrant(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error { return nil }
	reviewTasks(t, db)
	granted := reviewGrant(t, s, db)
	run := reviewStart(t, s, db, "review-launch")
	consume := func() (*v1.ModelResolution, error) {
		var out *v1.ModelResolution
		err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			out, err = s.ResolveGranted(ctx, tx, run, granted, "work")
			return err
		})
		return out, err
	}
	out, err := consume()
	if err != nil {
		t.Fatal(err)
	}
	if out.GetSelection().GetHarness() != "codex" || out.ReviewExceptionGrantId != granted || out.UserModelGrantId != "" || out.WinningSource == nil || out.WinningSource.Scope != nil {
		t.Fatalf("The review exception did not resolve from the default ladder: %v", out)
	}
	replay, err := consume()
	if err != nil || !proto.Equal(replay, out) {
		t.Fatalf("The original launch did not replay: %v", err)
	}
	run.LaunchID = "another-launch"
	if _, err := consume(); err == nil {
		t.Fatal("The exception authorized another launch.")
	}
}

// One review permission cannot authorize the replacement of a released process.
func TestIdleReviewerKeepsItsSingleStart(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error { return nil }
	reviewTasks(t, db)
	granted := reviewGrant(t, s, db)
	run := reviewStart(t, s, db, "review-launch")
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		r, err := s.ResolveGranted(ctx, tx, run, granted, "work")
		if err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "reviewer", "start", r); err != nil {
			return err
		}
		if err = s.Observe(ctx, tx, "reviewer", "start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement}); err != nil {
			return err
		}
		ok, err := s.CanContinue(ctx, tx, "reviewer", "start")
		if err != nil {
			return err
		}
		if ok {
			t.Error("The reviewer could release the only process the owner permitted.")
		}
		if _, err = s.ContinueResolution(ctx, tx, "reviewer", "start"); !errors.Is(err, ErrAssignment) {
			t.Errorf("The second start returned %v, want a refusal.", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
