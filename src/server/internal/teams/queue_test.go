package teams_test

import (
	"context"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// Two agents ask for the same help while the machine is full. The owner stops the first one, and the start
// that the second one asked for still waits.
func TestEqualStartsOfTwoAgentsWaitApart(t *testing.T) {
	t.Parallel()
	test := func(t *testing.T, db *store.Store) {
		workers := &fakeWorkers{}
		f, flows := boardToolsFixtureOn(t, db, workers), workflow.NewService(db)
		f.part.SetWorkflows(flows)
		workflowtest.Caller(t, db, testLead)
		const second = "0190a000-0000-7000-8000-0000000000b2"
		workflowtest.Exec(t, db, `INSERT INTO agents (id, project_id, machine_id, name, role, harness, state)
VALUES ($1, 'p1', $2, 'Second', 'lead', 'claude', 'working')`, second, testMachine)
		workflowtest.Caller(t, db, second)
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			run, err := workflowtest.RunOf(ctx, tx, "p1")
			workers.startErr = &agents.NoPlace{RunID: run, Agent: "builder", Reason: "The machine is full."}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		ask := func(agent, call string) string {
			t.Helper()
			reply, err := f.call(t, boardCall(agent, call, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Task: "Read the parser."}))
			id := reply.GetStartWorker().GetQueuedStartId()
			if err != nil || id == "" {
				t.Fatalf("The start does not wait: %v, %v", reply, err)
			}
			return id
		}
		first := ask(testLead, "0190a000-0000-7000-8000-0000000000c1")
		other := ask(second, "0190a000-0000-7000-8000-0000000000c2")
		if again := ask(testLead, "0190a000-0000-7000-8000-0000000000c3"); again != first {
			t.Error("The same agent waits twice for one start.")
		}
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if err := flows.CancelAsked(ctx, tx, testLead); err != nil {
				return err
			}
			var state string
			if err := tx.QueryRow(ctx, "SELECT state FROM workflow_queued_starts WHERE id = $1", other).Scan(&state); err != nil {
				return err
			}
			if state != "waiting" {
				t.Errorf("The start of the second agent is %s.", state)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_equal_starts"), store.ConnectionPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		test(t, db)
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "starts.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		test(t, db)
	})
}
