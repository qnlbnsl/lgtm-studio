package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestKeptGovernedAgentWatchRestoresContinuationAfterRestart(t *testing.T) {
	t.Parallel()
	t.Run("same-runner-run", func(t *testing.T) {
		t.Parallel()
		testKeptGovernedAgentWatch(t, true)
	})
	t.Run("adopted-runner-run", func(t *testing.T) {
		t.Parallel()
		testKeptGovernedAgentWatch(t, false)
	})
}

func testKeptGovernedAgentWatch(t *testing.T, sameRun bool) {
	f := newWorkersFixture(t, 16)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}}, "gpt-6.1-sol")
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	p := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
	}})
	f.service.SetModelPolicy(p)
	worker, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."})
	if err != nil {
		t.Fatal(err)
	}
	report := f.workerReport(t, worker)
	r := worker.Resolution
	observed := &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}
	started := report.started(report.run)
	started.ModelId, started.EffortId, started.ObservedSelection = proto.String(worker.ModelID), proto.String(worker.EffortID), observed
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, started)
	})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.connected, &linkv1.TurnEnded{AgentId: worker.ID, StartId: worker.StartID, RunId: report.run, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: observed})
	})
	// Reproduce the projection written before continuation_binding existed.
	old := f.record(t, worker.ID).ModelSelection
	old.ContinuationBinding = nil
	data, err := proto.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET model_selection=$2 WHERE id=$1", worker.ID, data)
	// A restarted server receives the keeper's inventory without any new agent report.
	restarted := NewService(f.db, nil, f.registry, f.service.commands, f.projects, nil, t.Context())
	restarted.SetModelPolicy(p)
	newRun := recordsID(t)
	if sameRun {
		newRun = report.run
	}
	storetest.Exec(t, f.observer, "UPDATE link_machines SET admitted_run_id=$2 WHERE machine_id=$1", f.connected, newRun)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return restarted.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{Starts: []*linkv1.HeldAgentStart{
			{AgentId: f.leadReport.agent, StartId: f.leadReport.start, RunId: newRun, ProcessAlive: true, Kept: true},
			{AgentId: worker.ID, StartId: worker.StartID, RunId: newRun, ProcessAlive: true, Kept: true},
		}})
	})
	client, token, _ := serveCollections(t, f.leadRecordsFixture, nil, p)
	agents, _ := openCollections(t, client, token)
	snapshot := nextCollectionFrame(t, agents, "the retained agent snapshot")
	var watched *v1.Agent
	for _, a := range snapshot.GetAll().GetAgents() {
		if a.Id == worker.ID {
			watched = a
		}
	}
	want := &v1.ModelContinuationBinding{RecipientAgentId: worker.ID, AssignmentId: r.AssignmentId, AssignmentResolutionId: r.Id, ClassificationRevision: r.ClassificationRevision, ActiveLaunchId: worker.StartID}
	if watched.GetState() != v1.AgentState_AGENT_STATE_IDLE || !proto.Equal(watched.GetModelSelection().GetContinuationBinding(), want) {
		t.Fatalf("The idle agent retained across restart must expose its active continuation: %v", watched)
	}
	// An incremental watch load must also recover the binding from the old projection.
	writeCollectionDouble(t, f.leadRecordsFixture, watched, nil, store.Saved)
	saved := nextCollectionFrame(t, agents, "the retained agent update").GetSaved()
	if !proto.Equal(saved.GetModelSelection().GetContinuationBinding(), want) {
		t.Fatal("The saved watch frame lost the active binding.")
	}
	if err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err := restarted.testContinuation(WithModelContinuation(ctx, saved.ModelSelection.ContinuationBinding), tx, f.connected, f.leadReport.agent, worker.ID, "What is the status?")
		return err
	}); err != nil {
		t.Fatalf("The watched continuation must wake the retained worker: %v", err)
	}
	if nextCollectionFrame(t, agents, "the woken agent update").GetSaved().GetActiveTurn() == 0 {
		t.Fatal("The watched continuation did not open a turn.")
	}
	// A completed assignment cannot inherit an old serialized binding.
	data, err = proto.Marshal(saved.ModelSelection)
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", worker.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET model_selection=$2 WHERE id=$1", worker.ID, data); err != nil {
			return err
		}
		return tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: worker.ID, Change: store.Saved})
	})
	if nextCollectionFrame(t, agents, "the completed assignment update").GetSaved().GetModelSelection().GetContinuationBinding() != nil {
		t.Fatal("The completed assignment retained a serialized continuation binding.")
	}
}
