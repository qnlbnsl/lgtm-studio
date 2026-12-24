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
	run := ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Reviewer, Area: md.Any, Complexity: md.Medium}, RunMode: "acp", ReviewedSubjectID: "subject", AuthorVendors: []string{"openai"}}, TaskID: "review", ClassificationRevision: 1, AssignmentID: "assignment", LaunchID: "launch"}
	consume := func(r ResolveRequest, rollback bool) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := s.ResolveGranted(ctx, tx, r, granted)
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
	changed := run
	changed.ClassificationRevision = 2
	if consume(changed, false) == nil {
		t.Fatal("A grant authorized changed task boundaries.")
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
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM model_policy_resolutions)=0 AND (SELECT count(*) FROM model_policy_thread_notes)=0 AND (SELECT consumed_resolution_id IS NULL FROM model_policy_grants WHERE id=$1)`, granted).Scan(&clean); err != nil {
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
			_, err := s.GrantSameVendorReview(ctx, tx, task.project, task.id, "request")
			return err
		})
		if !errors.Is(err, ErrAssignment) {
			t.Fatalf("The grant for task %s of project %s returned %v.", task.id, task.project, err)
		}
	}
}

func reviewTasks(t *testing.T, db *store.Store) {
	t.Helper()
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text,kind int,state text NOT NULL DEFAULT 'queued',subject_task_id text,series_id text,round int,classification_revision bigint NOT NULL DEFAULT 1);
INSERT INTO tasks(id,project_id,kind,subject_task_id) VALUES('review','project',3,'subject'),('other-review','project',3,'subject'),('build','project',1,NULL);
INSERT INTO tasks(id,project_id,kind,subject_task_id,state) VALUES('closed','project',3,'subject','done')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func reviewGrant(t *testing.T, s *Service, db *store.Store) string {
	t.Helper()
	var id string
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		id, err = s.GrantSameVendorReview(ctx, tx, "project", "review", "request")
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
	run := ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Reviewer, Area: md.Any, Complexity: md.Medium}, RunMode: "acp", ReviewedSubjectID: "subject", AuthorVendors: []string{"openai"}}, TaskID: "review", ClassificationRevision: 1, AssignmentID: "review-assignment", LaunchID: "review-launch"}
	consume := func() (*v1.ModelResolution, error) {
		var out *v1.ModelResolution
		err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			out, err = s.ResolveGranted(ctx, tx, run, granted)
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
