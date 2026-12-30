package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestFreshAssignmentRequiresTheRunningPlacementAndDoesNotLeavePartialWrites(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"compatible", "handed back", "account", "machine", "credential", "grant"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			s, db := fixture(t)
			var original *v1.ModelResolution
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text,kind integer,complexity integer,work_area integer,required_capabilities integer[] DEFAULT '{}',complexity_reason text,classification_revision bigint DEFAULT 1,tests_task_id text,paired_build_task_id text,subject_task_id text,files text[] DEFAULT '{}',state text DEFAULT 'ready',holder_agent_id text,read_only_boundary boolean DEFAULT false);
INSERT INTO tasks(id,project_id,kind,complexity,work_area,complexity_reason,state,holder_agent_id) VALUES('old','project',1,2,4,'A bounded backend change.','claimed','agent'),('next','project',1,2,4,'The next bounded backend change.','ready',NULL);
CREATE TABLE agents(id text PRIMARY KEY,start_id text,machine_id text,harness text,model_id text,effort_id text,sign_in_id text,sign_in_revision bigint,start_mode integer,state text,idle_release text,idle_previous_start text)`)
				if err != nil {
					return err
				}
				r, err := s.TaskRequest(ctx, tx, "old")
				if err != nil {
					return err
				}
				r.LaunchID, r.AssignmentID = "launch", "assignment"
				original, err = s.ResolveInTx(ctx, tx, r)
				if err != nil {
					return err
				}
				if original.Selection == nil {
					t.Fatalf("The initial fixture task did not resolve: %v", original)
				}
				if err = s.BindAssignment(ctx, tx, "agent", "start", original); err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `INSERT INTO agents VALUES('agent','start',$1,$2,$3,$4,$5,$6,1,'idle',NULL,NULL)`, original.Placement.MachineId, original.Selection.Harness, original.Selection.ModelId, original.Selection.EffortId, original.Placement.SignInId, original.Placement.CredentialRevision)
				if err != nil {
					return err
				}
				return s.Observe(ctx, tx, "agent", "start", &v1.ModelObservedSelection{ResolutionId: original.Id, Selection: proto.CloneOf(original.Selection), Placement: proto.CloneOf(original.Placement)})
			}); err != nil {
				t.Fatal(err)
			}
			s.options.ProcessBinding = nil
			load := s.options.Inventory
			s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
				i, err := load(ctx, q)
				switch change {
				case "account":
					i.Placements[0].SignInID = "another-account"
				case "machine":
					i.Placements[0].MachineID = "another-machine"
				case "credential":
					i.Placements[0].CredentialRevision++
				}
				return i, err
			}
			if change == "grant" {
				if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					original.UserModelGrantId = "consumed-grant"
					data, err := proto.Marshal(original)
					if err != nil {
						return err
					}
					_, err = tx.Exec(ctx, "UPDATE model_policy_assignments SET resolution=$1", data)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				next := "next"
				if change == "handed back" {
					next = "old"
					if _, err := tx.Exec(ctx, "UPDATE tasks SET state='queued',holder_agent_id=NULL WHERE id='old'"); err != nil {
						return err
					}
				}
				allowed := change == "compatible" || change == "handed back"
				result, refused := s.Assign(ctx, tx, "agent", next)
				if allowed {
					if refused != nil || result == nil || result.Id == original.Id || result.TaskId != next || result.Selection.ModelId != original.Selection.ModelId {
						t.Fatalf("Compatible reuse did not resolve the new task: %v, %v", result, refused)
					}
				} else if refused == nil {
					t.Fatal("A different actual placement or consumed grant authorized another assignment.")
				}
				var assignments, resolutions int
				if err := tx.QueryRow(ctx, "SELECT (SELECT count(*) FROM model_policy_assignments),(SELECT count(*) FROM model_policy_resolutions)").Scan(&assignments, &resolutions); err != nil {
					return err
				}
				want := 1
				if allowed {
					want = 2
				}
				if assignments != want || resolutions != want {
					t.Fatalf("The assignment left partial writes: assignments=%d, resolutions=%d", assignments, resolutions)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
