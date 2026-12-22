package modelpolicy

import (
	"connectrpc.com/connect"
	"context"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"testing"
)

func TestGrantConsumptionIsScopedAtomicAndChecksCurrentAuthority(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	// The task-card surface derives its project from the saved task.
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE tasks(id text PRIMARY KEY,project_id text,classification_revision bigint NOT NULL DEFAULT 1); INSERT INTO tasks(id,project_id) VALUES('task','project'),('other-task','project')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	request := connect.NewRequest(&v1.GrantModelOverrideRequest{Scope: &v1.ModelGrantScope{PolicyScope: projectScope(), TaskId: "task"}, Selection: &v1.ModelSelection{Harness: "codex", ModelId: "gpt-6.1-sol", CanonicalModel: "gpt-6.1-sol", Effort: v1.ModelEffort_MODEL_EFFORT_MEDIUM, EffortId: "medium", LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}, AuthoritySurface: v1.ModelGrantSurface_MODEL_GRANT_SURFACE_TASK_MODEL_CARD})
	request.Header().Set(store.RequestKeyHeader, "grant")
	granted, err := s.GrantModelOverride(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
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
	run := ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, TaskID: "task", ClassificationRevision: 1, AssignmentID: "assignment", LaunchID: "launch"}
	consume := func(r ResolveRequest, rollback bool) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := s.ResolveGranted(ctx, tx, r, granted.Msg.Grant.Id)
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
	wrong.TaskID = "other-task"
	if consume(wrong, false) == nil {
		t.Fatal("grant moved to another task")
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE tasks SET classification_revision=2 WHERE id='task'")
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
		_, err := tx.Exec(ctx, "UPDATE tasks SET classification_revision=1 WHERE id='task'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if consume(run, true) == nil {
		t.Fatal("test rollback failed")
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var clean bool
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM model_policy_resolutions)=0 AND (SELECT count(*) FROM model_policy_thread_notes)=0 AND (SELECT consumed_resolution_id IS NULL FROM model_policy_grants WHERE id=$1)`, granted.Msg.Grant.Id).Scan(&clean); err != nil {
			return err
		}
		if !clean {
			t.Fatal("A rolled-back launch retained grant consumption, its resolution or its applied note.")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = consume(run, false); err != nil {
		t.Fatal(err)
	}
	if err = consume(run, false); err != nil {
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

func TestGrantEndpointRefusesReadOnlyUserBeforeIssuanceOrReplay(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.Authorize = func(context.Context, Querier, *v1.ModelDefaultsScope, bool) (string, error) { return "", denied }
	for _, review := range []bool{false, true} {
		request := connect.NewRequest(&v1.GrantModelOverrideRequest{Scope: &v1.ModelGrantScope{PolicyScope: projectScope(), TaskId: "task", ReviewedSubjectId: "subject"}, AllowSameVendorReview: review, AuthoritySurface: v1.ModelGrantSurface_MODEL_GRANT_SURFACE_TASK_MODEL_CARD})
		request.Header().Set(store.RequestKeyHeader, "refused")
		if _, err := s.GrantModelOverride(t.Context(), request); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("Read-only grant request returned %v", err)
		}
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var grants int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM model_policy_grants").Scan(&grants); err != nil {
			return err
		}
		if grants != 0 {
			t.Fatal("A refused read-only request created a grant.")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestProjectGrantRequiresSavedExactCreationIntent(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error { return nil }
	intentRequest := connect.NewRequest(&v1.CreateModelProjectIntentRequest{RepositoryId: "repo", Goal: "Build the interface.", WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND})
	intentRequest.Header().Set(store.RequestKeyHeader, "intent")
	intent, err := s.CreateModelProjectIntent(t.Context(), intentRequest)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE agents(id text PRIMARY KEY,project_id text);CREATE TABLE thread_items(agent_id text,number bigint,origin text,kind text);INSERT INTO agents VALUES('lead','project');INSERT INTO thread_items VALUES('lead',1,'owner','user')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	request := connect.NewRequest(&v1.GrantModelOverrideRequest{Scope: &v1.ModelGrantScope{PolicyScope: repoScope(), RepositoryId: "repo", ProjectStartId: intent.Msg.IntentId, CreationIntentId: intent.Msg.IntentId}, Selection: &v1.ModelSelection{Harness: "codex", ModelId: "gpt-6.1-sol", CanonicalModel: "gpt-6.1-sol", Effort: v1.ModelEffort_MODEL_EFFORT_MEDIUM, EffortId: "medium", LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}, AuthoritySurface: v1.ModelGrantSurface_MODEL_GRANT_SURFACE_USER_MESSAGE, ThreadAgentId: "lead", UserMessageItem: 1})
	request.Header().Set(store.RequestKeyHeader, "project-grant")
	grant, err := s.GrantModelOverride(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	run := ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.Area("backend"), Complexity: md.ComplexityNone}, RunMode: "acp"}, AssignmentID: "new-lead", LaunchID: "new-lead"}
	consume := func(goal string) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := s.ResolveProjectGranted(ctx, tx, run, grant.Msg.Grant.Id, "repo", goal, v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND)
			return err
		})
	}
	if consume("A different project.") == nil {
		t.Fatal("grant moved to a different goal")
	}
	if err = consume("Build the interface."); err != nil {
		t.Fatal(err)
	}
	if err = consume("Build the interface."); err != nil {
		t.Fatalf("original replay: %v", err)
	}
	run.AssignmentID = "another-lead"
	if consume("Build the interface.") == nil {
		t.Fatal("intent authorized another assignment")
	}
}

func TestReviewSameVendorOnlyGrant(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.AuthorizeUser = func(context.Context, Querier, string, *v1.ModelDefaultsScope) error { return nil }
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE tasks(id text PRIMARY KEY,project_id text,classification_revision bigint NOT NULL DEFAULT 1); INSERT INTO tasks(id,project_id) VALUES('review','project')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	request := connect.NewRequest(&v1.GrantModelOverrideRequest{Scope: &v1.ModelGrantScope{PolicyScope: projectScope(), TaskId: "review", ReviewedSubjectId: "subject"}, AllowSameVendorReview: true, AuthoritySurface: v1.ModelGrantSurface_MODEL_GRANT_SURFACE_TASK_MODEL_CARD})
	request.Header().Set(store.RequestKeyHeader, "same-vendor-only")
	granted, err := s.GrantModelOverride(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	run := ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Reviewer, Area: md.Any, Complexity: md.Medium}, RunMode: "acp", ReviewedSubjectID: "subject", AuthorVendors: []string{"openai"}}, TaskID: "review", ClassificationRevision: 1, AssignmentID: "review-assignment", LaunchID: "review-launch"}
	consume := func() (*v1.ModelResolution, error) {
		var out *v1.ModelResolution
		err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			out, err = s.ResolveGranted(ctx, tx, run, granted.Msg.Grant.Id)
			return err
		})
		return out, err
	}
	out, err := consume()
	if err != nil {
		t.Fatal(err)
	}
	if out.GetSelection().GetHarness() != "codex" || out.ReviewExceptionGrantId != granted.Msg.Grant.Id || out.UserModelGrantId != "" || out.WinningSource == nil || out.WinningSource.Scope != nil {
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
