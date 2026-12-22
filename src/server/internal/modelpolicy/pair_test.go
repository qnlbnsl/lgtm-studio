package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestTestsFirstReservesDistinctBuilderBeforeEitherStart(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)

	changed := map[string]int{}
	s.taskChanged = func(_ context.Context, _ *store.Tx, task string) error { changed[task]++; return nil }
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		i, err := load(ctx, q)
		i.Placements[0].Models = append(i.Placements[0].Models, md.AdvertisedModel{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}})
		return i, err
	}
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text,kind integer,complexity integer,work_area integer,required_capabilities integer[] DEFAULT '{}',complexity_reason text,classification_revision bigint DEFAULT 1,tests_task_id text,paired_build_task_id text,subject_task_id text,files text[] DEFAULT '{}',state text DEFAULT 'ready',holder_agent_id text,whole_flow_review boolean DEFAULT false,read_only_boundary boolean DEFAULT false,outcome text,completed_by_agent_id text,depends_on text[] DEFAULT '{}');
 INSERT INTO tasks(id,project_id,kind,complexity,work_area,complexity_reason,tests_task_id) VALUES('build','project',1,2,4,'A bounded backend change.','tests');
 INSERT INTO tasks(id,project_id,kind,complexity,work_area,complexity_reason,paired_build_task_id) VALUES('tests','project',2,2,4,'Tests for the bounded backend change.','build')`)
		if err != nil {
			return err
		}
		r, err := s.TaskRequest(ctx, tx, "tests")
		if err != nil {
			return err
		}
		r.LaunchID = "test-launch"
		r.AssignmentID = "test-assignment"
		r.Request.TargetMachine = "machine"
		out, err := s.ResolveInTx(ctx, tx, r)
		if err != nil {
			return err
		}
		if out.GetSelection().GetCanonicalModel() != "gpt-6-luna" || out.PairedAssignmentId == "" {
			t.Fatalf("missing distinct tests-first reservation: %v", out)
		}
		r, err = s.TaskRequest(ctx, tx, "build")
		if err != nil {
			return err
		}
		r.LaunchID = "build-launch"
		r.AssignmentID = "build-assignment"
		r.Request.TargetMachine = "machine"
		build, err := s.ResolveInTx(ctx, tx, r)
		if err != nil {
			return err
		}
		if build.GetSelection().GetCanonicalModel() != "gpt-6.1-sol" || build.PairedAssignmentId != out.PairedAssignmentId {
			t.Fatalf("builder did not retain the pair: %v", build)
		}
		if err = s.BindAssignment(ctx, tx, "builder-agent", "builder-start", build); err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "test-agent", "test-start", out); err != nil {
			return err
		}
		return s.Observe(ctx, tx, "builder-agent", "builder-start", &v1.ModelObservedSelection{ResolutionId: build.Id, Selection: out.Selection, Placement: build.Placement})
	})
	if err != nil {
		t.Fatal(err)
	}

	if changed["build"] < 2 || changed["tests"] < 2 {
		t.Fatalf("Assignment or discrepancy changes were not published: %v", changed)
	}
	err = db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var n int
		err := tx.QueryRow(ctx, "SELECT count(*) FROM model_policy_assignments WHERE state='blocked'").Scan(&n)
		if err == nil && n != 2 {
			t.Errorf("invalid pair blocked %d seats, want 2", n)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAdHocTestsUseTheSavedBuilderAndBlockBothSeats(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		i, e := load(ctx, q)
		i.Placements[0].Models = append(i.Placements[0].Models, md.AdvertisedModel{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}})
		i.Placements = append(i.Placements, md.Placement{MachineID: "machine", SignInID: "studio-claude", CredentialRevision: 1, Harness: "claude", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "claude-sonnet-5-5", Canonical: "claude-sonnet-5-5", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}})
		return i, e
	}
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		req := ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}, RunMode: "acp"}, LaunchID: "builder", AssignmentID: "builder"}
		b, e := s.ResolveInTx(ctx, tx, req)
		if e != nil {
			return e
		}
		if b.Selection == nil {
			t.Fatal("builder refused")
		}
		if e = s.BindAssignment(ctx, tx, "build-agent", "build-start", b); e != nil {
			return e
		}
		if e = s.Observe(ctx, tx, "build-agent", "build-start", &v1.ModelObservedSelection{ResolutionId: b.Id, Selection: b.Selection, Placement: b.Placement}); e != nil {
			return e
		}
		req.Request.Key.Kind = md.TestWriter
		req.LaunchID = "tests"
		req.AssignmentID = "tests"
		req.PairedAssignmentID = "builder"
		tests, e := s.ResolveInTx(ctx, tx, req)
		if e != nil {
			return e
		}
		if tests.Selection == nil || tests.Selection.CanonicalModel == b.Selection.CanonicalModel || tests.PairedAssignmentId == "" {
			t.Fatalf("ad hoc test writer was not separated: %v", tests)
		}
		if e = s.BindAssignment(ctx, tx, "test-agent", "test-start", tests); e != nil {
			return e
		}
		// A quota refusal before startup may replace the test seat without changing its builder.
		if e = s.RefuseAttempt(ctx, tx, tests.Id, "quota_exhausted"); e != nil {
			return e
		}
		next, e := s.RetryAttempt(ctx, tx, tests.Id)
		if e != nil {
			return e
		}
		if next.Selection == nil || next.PairedAssignmentId != tests.PairedAssignmentId || next.Selection.CanonicalModel == tests.Selection.CanonicalModel {
			t.Fatalf("paired quota retry lost its separation: %v", next)
		}
		tests = next
		if e = s.BindAssignment(ctx, tx, "test-agent", "retry-start", tests); e != nil {
			return e
		}
		if e = s.Observe(ctx, tx, "test-agent", "retry-start", &v1.ModelObservedSelection{ResolutionId: tests.Id, Selection: tests.Selection, Placement: tests.Placement}); e != nil {
			return e
		}
		if e = s.CheckCompletion(ctx, tx, "test-agent", ""); e != nil {
			return e
		}
		// The builder's immutable resolution predates the pair. Its later drift must still block both.
		if e = s.Observe(ctx, tx, "build-agent", "build-start", &v1.ModelObservedSelection{ResolutionId: b.Id, Selection: tests.Selection, Placement: b.Placement}); e != nil {
			return e
		}
		var n int
		if e = tx.QueryRow(ctx, "SELECT count(*) FROM model_policy_assignments WHERE state='blocked'").Scan(&n); e != nil {
			return e
		}
		if n != 2 {
			t.Fatalf("blocked %d seats, want two", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
