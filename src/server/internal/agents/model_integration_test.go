package agents

import (
	"context"
	"errors"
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
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestGovernedWorkerContinuationAndDriftStop(t *testing.T) {
	f := newWorkersFixture(t, 16)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatalf("The model policy schema could not be installed: %v", err)
	}
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}}, "gpt-6.1-sol")
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	credentialRevision := uint64(1)
	p := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireClientPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: credentialRevision, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
	}})
	f.service.SetModelPolicy(p)
	request := WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."}
	for _, raw := range []WorkerStart{func() WorkerStart { r := request; r.ModelID = proto.String("gpt-6.1-sol"); return r }(), func() WorkerStart { r := request; r.ComplexityReason = ""; return r }()} {
		if _, err := f.start(t, raw); err == nil {
			t.Fatal("An ungoverned model choice or missing classification was accepted.")
		}
	}
	if storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM model_policy_resolutions") != 0 {
		t.Fatal("A refused start left a resolution behind.")
	}
	worker, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	start := f.lastStart(t)
	if start.GetLaunchPolicy() == nil || worker.Resolution == nil || start.LaunchPolicy.ResolutionId != worker.Resolution.Id || worker.Resolution.ClassificationRevision != 1 {
		t.Fatal("The result and command did not retain the same governed classification.")
	}
	r := worker.Resolution
	report := f.workerReport(t, worker)
	started := report.started(report.run)
	started.ModelId, started.EffortId = start.ModelId, start.EffortId
	started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, started)
	})
	var binding *v1.ModelContinuationBinding
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		var err error
		binding, err = p.Binding(ctx, tx, worker.ID)
		return err
	})
	deliver := func(b *v1.ModelContinuationBinding) error {
		return f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			_, err := f.service.MessageWorker(WithModelContinuation(ctx, b), tx, f.connected, f.leadReport.agent, worker.ID, "Keep the assignment's existing boundary.")
			return err
		})
	}
	if !errors.Is(deliver(nil), modelpolicy.ErrAssignment) {
		t.Fatal("A message without its assignment binding was accepted.")
	}
	if err := deliver(binding); err != nil {
		t.Fatalf("A valid continuation was refused: %v", err)
	}
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		page, err := readThreadPage(ctx, tx, worker.ID, ^uint64(0))
		if err != nil {
			return err
		}
		if err := f.service.fillModelNotes(ctx, tx, worker.ID, page.Items); err != nil {
			return err
		}
		var initial, continuation bool
		for _, item := range page.Items {
			if item.Kind != v1.ThreadItemKind_THREAD_ITEM_KIND_USER {
				continue
			}
			if !proto.Equal(item.ModelResolution, r) {
				t.Fatal("The saved message lost its original requested resolution.")
			}
			if v := item.ContinuationValidation; v != nil {
				continuation = proto.Equal(v.Binding, binding) && len(v.Rejections) == 0 && proto.Equal(v.ActualPlacement, r.Placement)
			} else {
				initial = true
			}
		}
		if !initial || !continuation {
			t.Fatal("The thread did not project both launch authority and continuation evidence.")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	bad := proto.CloneOf(started.ObservedSelection)
	bad.Selection.ModelId, bad.Selection.CanonicalModel = "gpt-6-luna", "gpt-6-luna"
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.connected, &linkv1.TurnEnded{AgentId: worker.ID, StartId: worker.StartID, RunId: report.run, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: bad})
	})
	if !storetest.Scalar[bool](t, f.observer, "SELECT EXISTS(SELECT FROM agent_stop_intents WHERE agent_id=$1 AND owner_requested_by='model_discrepancy')", worker.ID) {
		t.Fatal("Observed drift did not request a process stop.")
	}
	got := f.record(t, worker.ID)
	if !got.GetModelSelection().GetModelDiscrepancy() || got.GetModelId() != r.Selection.ModelId || got.GetModelSelection().GetRequested().GetId() != r.Id {
		t.Fatal("Observed drift replaced the requested selection or failed to block the process.")
	}
	before := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM link_commands")
	if !errors.Is(deliver(binding), modelpolicy.ErrAssignment) {
		t.Fatal("A blocked process received a continuation.")
	}
	if storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM link_commands") != before {
		t.Fatal("A refused continuation queued a command.")
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, &linkv1.AgentEnded{AgentId: worker.ID, StartId: worker.StartID, RunId: report.run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED})
	})
	credentialRevision++
	f.service.commands = resumeCommandFixture{f.commands}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := f.service.resumeLocked(ctx, tx, f.connected, worker.ID, resumeRequest{})
		return err
	})
	replacement := f.lastStart(t)
	if replacement.GetLaunchPolicy().GetResolutionId() == r.Id || replacement.GetLaunchPolicy().GetPlacement().GetCredentialRevision() != credentialRevision || replacement.GetResumeSessionId() != "" {
		t.Fatal("A replacement under changed credentials reused the old resolution or session.")
	}
}
