package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestTestsFirstReservesDistinctBuilderBeforeEitherStart(t *testing.T) {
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
