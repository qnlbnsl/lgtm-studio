package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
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

func TestRepositoryLeadCannotChooseProjectModel(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	parent := f.leadReport
	storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", parent.machine)
	f.apply(t, parent.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyIsolation(ctx, tx, parent.machine, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		}, time.Now())
	})
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true}))
	service := projects.NewService(f.db, nil, f.registry, repositoryChatCommands{resumeCommandFixture{f.commands}}, nil, t.Context())
	service.SetAgentLifecycle(f.service)
	for field, start := range map[string]projects.AgentProjectStart{
		"harness": {Harness: "claude"},
		"model":   {ModelID: proto.String("claude-sonnet-5-5")},
		"effort":  {EffortID: proto.String("medium")},
	} {
		start.MachineID, start.RepositoryID, start.StartedBy = parent.machine, parent.repository, parent.agent
		start.Goal = "Build the backend."
		start.WorkArea = v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND
		start.Permission = v1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
		err := f.write(t, parent.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			_, err := service.StartAgentProject(ctx, tx, start)
			return err
		})
		if !errors.Is(err, modelpolicy.ErrAssignment) {
			t.Errorf("A repository lead supplied %s and got %v, want an assignment refusal.", field, err)
		}
	}
}

func TestGovernedWorkerContinuationAndDriftStop(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 16)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations(), board.Migrations()); err != nil {
		t.Fatalf("The model policy schema could not be installed: %v", err)
	}
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}}, "gpt-6.1-sol")
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	credentialRevision := uint64(1)
	p := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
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
	projected := f.record(t, worker.ID)
	if projected.GetModelSelection().GetContinuationBinding().GetActiveLaunchId() != worker.StartID {
		t.Fatal("The watched agent must expose the exact continuation binding for owner posts.")
	}
	var binding *v1.ModelContinuationBinding
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		var err error
		binding, err = p.Binding(ctx, tx, worker.ID)
		return err
	})
	work := board.New(f.db, f.registry, nil)
	work.SetModelPolicy(p)
	f.service.WorkerBoard = work
	work.SetWake(f.service.WakeAgent)
	var postID string
	sent := 0
	deliver := func(binding *v1.ModelContinuationBinding) error {
		sent++
		return f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			result, err := work.Post(ctx, tx, f.leadReport.agent, &linkv1.PostRequest{
				Kind: linkv1.PostKind_POST_KIND_REQUEST, ActionRequired: true, ToAgentIds: []string{worker.ID},
				Continuations: []*v1.ModelContinuationBinding{binding}, Text: fmt.Sprintf("Keep the assignment's existing boundary, part %d.", sent),
			})
			if err != nil {
				return err
			}
			if len(result.WakeOutcomes) != 1 || result.WakeOutcomes[0].Refusal != 0 {
				return modelpolicy.ErrAssignment
			}
			postID = result.PostId
			return nil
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
	// The queued board wake must retain its refusal when placement changes before release.
	credentialRevision++
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.connected, &linkv1.TurnEnded{AgentId: worker.ID, StartId: worker.StartID, RunId: report.run, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: started.ObservedSelection})
	})
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id=$1", worker.ID); n != 0 {
		t.Fatalf("stale wake left %d queued messages", n)
	}
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		outcomes, err := p.WakeOutcomes(ctx, tx, postID)
		if err != nil {
			return err
		}
		if len(outcomes) != 1 || outcomes[0].Refusal == 0 {
			t.Fatal("the queue retired its message without retaining the recipient refusal")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	credentialRevision--
	if err := deliver(binding); err != nil {
		t.Fatal(err)
	}
	driftTurn := storetest.Scalar[uint64](t, f.observer, "SELECT active_turn FROM agents WHERE id=$1", worker.ID)
	bad := proto.CloneOf(started.ObservedSelection)
	bad.Selection.ModelId, bad.Selection.CanonicalModel = "gpt-6-luna", "gpt-6-luna"
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.connected, &linkv1.TurnEnded{AgentId: worker.ID, StartId: worker.StartID, RunId: report.run, Turn: driftTurn, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: bad})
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

func TestGovernedWorkerDefinitiveQuotaRefusalRetriesOnce(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 16)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}}, "gpt-6.1-sol")
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	p := quotaPolicy(f.db, f.connected)
	f.service.SetModelPolicy(p)
	request := WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."}
	worker, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	first := f.lastStart(t)
	// A failed start can retain an earlier native mode when the next harness resolves to ACP.
	// Its replacement must use the new immutable placement rather than that saved mode.
	storetest.Exec(t, f.observer, "UPDATE agents SET run_mode=$2 WHERE id=$1", worker.ID, modeInteractive)
	report := f.workerReport(t, worker)
	failure := &linkv1.AgentStartFailed{AgentId: worker.ID, StartId: worker.StartID, RunId: report.run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED, ObservedSelection: &v1.ModelObservedSelection{ResolutionId: first.LaunchPolicy.ResolutionId, Selection: proto.CloneOf(first.LaunchPolicy.ApprovedModel.Model), Placement: proto.CloneOf(first.LaunchPolicy.Placement)}}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, f.connected, failure)
	})
	starts := f.resumeStarts(t, f.connected)
	if len(starts) != 2 {
		t.Fatalf("queued %d starts after definitive refusal, want two", len(starts))
	}
	second := starts[1].GetStartAgent()
	if second.RunMode == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || second.AgentId != first.AgentId || second.LaunchPolicy.AttemptId == first.LaunchPolicy.AttemptId || second.LaunchPolicy.Placement.SignInId == first.LaunchPolicy.Placement.SignInId {
		t.Fatalf("retry did not retain the logical agent with a fresh attempt and binding: %v", second)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, f.connected, failure)
	})
	if n := len(f.resumeStarts(t, f.connected)); n != 2 {
		t.Fatalf("duplicate failure queued %d starts", n)
	}
	var n int
	if err = f.observer.QueryRow(t.Context(), `SELECT count(DISTINCT launch_id) FROM model_policy_resolutions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("retry split %d logical launches", n)
	}
}

// Only a refused worktree proves that a failed start wrote nothing. Any other failure can follow a
// write, so its assignment stays and a review of the task still refuses it (issue 2567).
func TestRefusedWorktreeReleasesItsAssignment(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		reason   linkv1.AgentReportReason
		attempt  string
		observed bool
		want     string
	}{
		{"worktree refused", linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, "uncertain", false, "cancelled"},
		{"worktree refused after an observation", linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, "uncertain", true, "active"},
		{"worktree refused after the attempt ended", linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, "ended", false, "active"},
		{"other", linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER, "uncertain", false, "active"},
		{"start timed out", linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT, "uncertain", false, "active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newWorkersFixture(t, 16)
			if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
				t.Fatal(err)
			}
			f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}}, "gpt-6.1-sol")
			storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
			f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
				return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
			}}))
			worker, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."})
			if err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.observer, "UPDATE model_policy_assignments SET task_id='task' WHERE agent_id=$1", worker.ID)
			storetest.Exec(t, f.observer, "UPDATE model_policy_attempts SET state=$2 WHERE resolution_id=$1", worker.Resolution.Id, tc.attempt)
			failure := &linkv1.AgentStartFailed{AgentId: worker.ID, StartId: worker.StartID, RunId: f.workerReport(t, worker).run, Reason: tc.reason}
			if tc.observed {
				failure.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: worker.Resolution.Id, Selection: proto.CloneOf(worker.Resolution.Selection), Placement: proto.CloneOf(worker.Resolution.Placement)}
			}
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStartFailed(ctx, tx, f.connected, failure)
			})
			if got := storetest.Scalar[string](t, f.observer, "SELECT state FROM model_policy_assignments WHERE agent_id=$1", worker.ID); got != tc.want {
				t.Errorf("The assignment is %s, want %s.", got, tc.want)
			}
			if got := storetest.Scalar[string](t, f.observer, "SELECT state FROM model_policy_attempts WHERE resolution_id=$1", worker.Resolution.Id); got != "ended" {
				t.Errorf("The attempt is %s, want ended.", got)
			}
		})
	}
}

func TestGovernedAdHocTestWriterStartsAgainstVerifiedBuilder(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 16)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}, "gpt-6-luna": {"medium", "high"}}, "gpt-6.1-sol")
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	p := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{
			{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}},
			{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}},
		}}}}, nil
	}})
	f.service.SetModelPolicy(p)
	request := WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."}
	builder, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	testsRequest := request
	testsRequest.Role = v1.AgentRole_AGENT_ROLE_TEST_WRITER
	testsRequest.Task = "Write independent tests for the parser."
	testsRequest.PairedAssignmentID = builder.Resolution.AssignmentId
	before := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agents")
	if _, err := f.start(t, testsRequest); err == nil {
		t.Fatal("unobserved builder acquired a test writer")
	}
	if storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agents") != before {
		t.Fatal("refused pair left a partial worker")
	}
	observe := func(worker StartedWorker) (reportLead, *linkv1.AgentStarted) {
		report := f.workerReport(t, worker)
		started := report.started(report.run)
		started.ModelId, started.EffortId = proto.String(worker.ModelID), proto.String(worker.EffortID)
		started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: worker.Resolution.Id, Selection: proto.CloneOf(worker.Resolution.Selection), Placement: proto.CloneOf(worker.Resolution.Placement)}
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, f.connected, started)
		})
		return report, started
	}
	builderReport, builderStarted := observe(builder)
	tests, err := f.start(t, testsRequest)
	if err != nil {
		t.Fatalf("a governed ad hoc test writer did not start: %v", err)
	}
	if tests.Resolution.Selection.CanonicalModel == builder.Resolution.Selection.CanonicalModel || tests.Resolution.PairedAssignmentId == "" || f.lastStart(t).LaunchPolicy.ResolutionId != tests.Resolution.Id {
		t.Fatal("test writer lost its independent reservation or launch policy")
	}
	observe(tests)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error { return p.CheckCompletion(ctx, tx, tests.ID, "") })
	bad := proto.CloneOf(builderStarted.ObservedSelection)
	bad.Selection.ModelId, bad.Selection.CanonicalModel = "gpt-6-luna", "gpt-6-luna"
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.connected, &linkv1.TurnEnded{AgentId: builder.ID, StartId: builder.StartID, RunId: builderReport.run, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: bad})
	})
	if storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM model_policy_assignments WHERE state='blocked'") != 2 {
		t.Fatal("builder drift did not block both ad hoc seats")
	}
	if err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return p.CheckCompletion(ctx, tx, tests.ID, "")
	}); !errors.Is(err, modelpolicy.ErrAssignment) {
		t.Fatalf("a discrepant pair retained test completion: %v", err)
	}
}

func TestReviewLegacyQueuedFollowupSurvivesPolicyEnablement(t *testing.T) {
	t.Parallel()
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)
	f.send(t, lead, "Keep the owner's queued follow-up.", 2, 3)
	f.settleSteer(t, lead, 0, link.OutcomeUnsupported)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true}))
	f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireAgent(t, lead, "working", 3)
	f.requireMessage(t, lead, 3, 3, "owner", "sent")
	prompts := f.agentCommands(t, lead, link.CommandPrompt)
	if len(prompts) != 2 || prompts[1].GetPrompt().GetText() != "Keep the owner's queued follow-up." {
		t.Fatal("The upgrade discarded the owner's queued message.")
	}
	// Messages written after the upgrade have the same owner authority.
	f.send(t, lead, "An owner can always continue the conversation.", 3, 4)
}

func TestOwnerMessagesDoNotValidateModelBinding(t *testing.T) {
	t.Parallel()
	for _, selected := range []bool{false, true} {
		name := "without a model selection"
		if selected {
			name = "with a blocked model selection"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSteerFixture(t)
			lead := f.idleLead(t, f.connected)
			if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
				t.Fatal(err)
			}
			if selected {
				raw, err := proto.Marshal(&v1.AgentModelSelection{ModelDiscrepancy: true, Requested: &v1.ModelResolution{Id: "blocked-resolution", Selection: &v1.ModelSelection{Harness: "claude", ModelId: "claude-opus-5-5", CanonicalModel: "claude-opus-5-5"}, Placement: &v1.ModelPlacement{MachineId: lead.machine, RunMode: "acp"}}})
				if err != nil {
					t.Fatal(err)
				}
				storetest.Exec(t, f.observer, "INSERT INTO model_policy_agent_selections(agent_id,start_id,selection) VALUES($1,$2,$3)", lead.agent, lead.start, raw)
			}
			f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true}))
			f.send(t, lead, "The owner can address a blocked agent.", 2, 2)
			f.send(t, lead, "The owner's follow-up must also reach it.", 2, 3)
			f.settleSteer(t, lead, 0, link.OutcomeUnsupported)
			f.requireAgent(t, lead, "working", 2)
			f.requireMessage(t, lead, 3, 2, "owner", "sent")
			f.requireWaiting(t, lead, 3)
			prompts := f.agentCommands(t, lead, link.CommandPrompt)
			steers := f.commands.steersOf(lead)
			if len(prompts) != 1 || len(steers) != 1 {
				t.Fatal("A blocked binding intercepted an owner message.")
			}
			for _, command := range []*linkv1.Command{prompts[0], {Action: &linkv1.Command_Steer{Steer: steers[0].steer}}} {
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					allowed, err := f.service.CheckCommandModel(ctx, tx, lead.machine, command)
					if err == nil && !allowed {
						t.Errorf("The transport guard refused the owner's %T.", command.Action)
					}
					return err
				})
			}
		})
	}
}

func TestReviewHealthyOwnerMessageDispatch(t *testing.T) {
	t.Parallel()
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
	started := report.started(report.run)
	started.ModelId, started.EffortId = proto.String(worker.ModelID), proto.String(worker.EffortID)
	started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: worker.Resolution.Id, Selection: proto.CloneOf(worker.Resolution.Selection), Placement: proto.CloneOf(worker.Resolution.Placement)}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, started)
	})
	message := sendOwnerMessage(t, f.actionsFixture, report, "Continue within the current assignment.")
	payload := storetest.Scalar[[]byte](t, f.observer, "SELECT payload FROM link_commands WHERE machine_id=$1 AND action='steer' ORDER BY seq DESC LIMIT 1", f.connected)
	command := new(linkv1.Command)
	if err := proto.Unmarshal(payload, command); err != nil {
		t.Fatal(err)
	}
	if steer := command.GetSteer(); steer.GetAgentId() != worker.ID || steer.GetStartId() != worker.StartID || steer.GetItem() != message.Item {
		t.Fatal("The queued Steer did not address the owner's message.")
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		allowed, err := f.service.CheckCommandModel(ctx, tx, f.connected, command)
		if err == nil && !allowed {
			t.Error("The transport guard refused the owner's message to a healthy governed worker.")
		}
		return err
	})
	// The stored origin supplies owner authority. Missing bindings never supply it.
	for _, sender := range []struct{ name, id string }{{"lead", f.leadReport.agent}, {"worker", worker.ID}} {
		t.Run(sender.name+" requires a binding", func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			storetest.Exec(t, f.observer, "UPDATE thread_items SET origin='agent',origin_agent_id=$3 WHERE agent_id=$1 AND number=$2", worker.ID, message.Item, sender.id)
			for _, action := range []*linkv1.Command{command, {Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{AgentId: worker.ID, StartId: worker.StartID, Turn: message.Item}}}} {
				f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
					allowed, err := f.service.CheckCommandModel(ctx, tx, f.connected, action)
					if err == nil && allowed {
						t.Errorf("The transport guard accepted an unbound %s %T.", sender.name, action.Action)
					}
					return err
				})
			}
		})
	}
}

func TestGovernedReviewerRepair(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 16)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations(), board.Migrations(), store.Migrations{Part: "signins", Files: os.DirFS("../signins/migrations")}); err != nil {
		t.Fatal(err)
	}
	f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}, "gpt-6-luna": {"medium", "high"}}, "gpt-6.1-sol")
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	signInID := recordsID(t)
	f.selectionDescription(t, "claude", map[string][]string{"claude-sonnet-5-5": {"medium", "high"}}, "claude-sonnet-5-5")
	p := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{
			{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}},
			{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}},
		}}, {MachineID: f.connected, SignInID: signInID, CredentialRevision: 1, Harness: "claude", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "claude-sonnet-5-5", Canonical: "claude-sonnet-5-5", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
	}})
	f.service.SetModelPolicy(p)
	request := WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."}
	builder, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(worker StartedWorker) (reportLead, *linkv1.AgentStarted) {
		report := f.workerReport(t, worker)
		started := report.started(report.run)
		started.ModelId, started.EffortId = proto.String(worker.ModelID), proto.String(worker.EffortID)
		started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: worker.Resolution.Id, Selection: proto.CloneOf(worker.Resolution.Selection), Placement: proto.CloneOf(worker.Resolution.Placement)}
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, f.connected, started)
		})
		return report, started
	}
	observe(builder)
	request.Role = v1.AgentRole_AGENT_ROLE_REVIEWER
	request.Task = "Review the parser."
	request.PermissionLevel = v1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	if _, err := f.start(t, request); !errors.Is(err, errWorkerReviewSubject) {
		t.Fatalf("A reviewer without submitted work was refused with %v.", err)
	}
	project := storetest.Scalar[string](t, f.observer, "SELECT project_id FROM agents WHERE id = $1", request.LeadID)
	sprint, observation := recordsID(t), recordsID(t)
	storetest.Exec(t, f.observer, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES($1,$2,'repo',1,'Parser','Repair it.',1,'build',1,1,'{}','',decode(repeat('00',32),'hex'))`, sprint, project)
	storetest.Exec(t, f.observer, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,work_area,complexity_reason,state,added_by_owner,files_changed)
 VALUES($1,$2,$3,1,'Observe the parser','Look at it.',$4,'{}','{}','',$5,$6,'One screen.','queued',false,'{}')`,
		observation, project, sprint, int32(linkv1.TaskKind_TASK_KIND_OTHER), int32(request.Complexity), int32(request.WorkArea))
	request.TaskID = observation
	if _, err := f.start(t, request); !errors.Is(err, errWorkerTaskRole) {
		t.Fatalf("A reviewer of a task for a builder was refused with %v.", err)
	}
	storetest.Exec(t, f.observer, "UPDATE tasks SET kind=$2 WHERE id=$1", observation, int32(linkv1.TaskKind_TASK_KIND_TESTS))
	writer := request
	writer.Role, writer.PermissionLevel = v1.AgentRole_AGENT_ROLE_TEST_WRITER, v1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED
	if _, err := f.start(t, writer); !errors.Is(err, errWorkerTestsUnpaired) {
		t.Fatalf("A test writer without a build task was refused with %v.", err)
	}
	request.TaskID = ""
	request.ReviewedSubjectID = builder.Resolution.AssignmentId
	first, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	worker, observed := observe(first)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, worker.machine, &linkv1.TurnEnded{
			AgentId: worker.agent, StartId: worker.start, RunId: worker.run, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: observed.ObservedSelection,
		})
	})
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.StopWorker(ctx, tx, worker.machine, request.LeadID, worker.agent)
	})
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	request.PreviousReviewer = first.ID
	request.Task = "Check the parser repair."
	again, err := f.start(t, request)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID || again.Resolution.AssignmentId == first.Resolution.AssignmentId || again.StartID == first.StartID || f.lastStart(t).GetResumeSessionId() == "" || f.lastStart(t).GetLaunchPolicy().GetResolutionId() != again.Resolution.Id {
		t.Fatalf("reviewer %s did not resume on its new governed assignment, got %s", first.ID, again.ID)
	}
	observe(again)
}

func quotaPolicy(db *store.Store, machine string) *modelpolicy.Service {
	// Two independently bound accounts make quota fallback observable without changing harnesses.
	return modelpolicy.New(modelpolicy.Options{Store: db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		inv := modelpolicy.Inventory{Revision: "snapshot"}
		for i, id := range []string{"first", "second"} {
			inv.Placements = append(inv.Placements, md.Placement{MachineID: machine, SignInID: "local:" + machine + ":codex:" + id, CredentialRevision: 1, Harness: "codex", RunMode: "acp", Priority: i, EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}})
		}
		return inv, nil
	}})
}

func TestImportQuotaRefusal(t *testing.T) {
	for _, sqlite := range []bool{true, false} {
		t.Run(map[bool]string{true: "SQLite", false: "PostgreSQL"}[sqlite], func(t *testing.T) {
			t.Parallel()
			var db *store.Store
			var svc *Service
			var machine, lead string
			if sqlite {
				f, id := sqliteImportLead(t)
				db, svc, machine, lead = f.db, f.service, f.machine, id
				if err := db.Migrate(t.Context(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
					t.Fatal(err)
				}
				setupImportPolicyMachine(t, f)
			} else {
				f := newWorkersFixture(t, 16)
				db, svc, machine, lead = f.db, f.service, f.connected, f.leadReport.agent
				if err := db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
					t.Fatal(err)
				}
				f.selectionDescription(t, "codex", map[string][]string{"gpt-6.1-sol": {"medium", "high"}}, "gpt-6.1-sol")
				storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", machine)
			}
			svc.SetModelPolicy(quotaPolicy(db, machine))
			var worker StartedWorker
			var project string
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				if err := tx.QueryRow(ctx, "UPDATE projects SET import_request_id=NULL,kind='work',branch='topic',merge_target='main' WHERE lead_agent_id=$1 RETURNING id", lead).Scan(&project); err != nil {
					t.Fatal(err)
				}
				var err error
				worker, err = svc.StartWorker(ctx, tx, machine, WorkerStart{LeadID: lead, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."})
				if err != nil {
					t.Fatal(err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			// Replay the same governed start at each boundary, with a second account available.
			for _, scenario := range []string{"lead stopped", "lead ended", "lead archived session", "worker ending", "worker ended", "worker Define", "worker archived", "machine reconnects", "ordinary retry", "resumed retry"} {
				t.Run(scenario, func(t *testing.T) {
					rollback := store.NewDomainError("Roll back the test case.")
					err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						if _, err := svc.registry.Lock(ctx, tx, machine); err != nil {
							t.Fatal(err)
						}
						exec := func(sql string, args ...any) {
							t.Helper()
							if _, err := tx.Exec(ctx, sql, args...); err != nil {
								t.Fatal(err)
							}
						}
						if scenario != "ordinary retry" && scenario != "machine reconnects" && scenario != "resumed retry" {
							exec("UPDATE projects SET kind='import', import_request_id='test' WHERE id=$1", project)
						}
						if strings.HasPrefix(scenario, "lead") {
							exec("UPDATE agents SET project_id='previous' WHERE id=$1", lead)
							exec("UPDATE repository_folders SET held_by_agent_id=NULL WHERE held_by_agent_id=$1", lead)
							exec("UPDATE agents SET role='lead',started_by_agent_id=NULL,task=NULL WHERE id=$1", worker.ID)
							exec("UPDATE projects SET lead_agent_id=$1 WHERE id=$2", worker.ID, project)
						}
						switch scenario {
						case "lead ended", "lead archived session", "worker ended":
							data, err := proto.Marshal(&linkv1.ImportSession{Archived: true, Report: "Partial."})
							if err != nil {
								t.Fatal(err)
							}
							exec("UPDATE projects SET import_status=3,import_session=$1 WHERE id=$2", data, project)
						case "worker ending":
							exec("UPDATE projects SET import_end_requested=true WHERE id=$1", project)
						case "worker archived":
							exec("UPDATE projects SET archived=true WHERE id=$1", project)
						case "worker Define":
							exec("CREATE TABLE project_stages(project_id text,phase_id text,end_result_agreed boolean)")
							exec("INSERT INTO project_stages VALUES($1,'define',false)", project)
						}
						if scenario == "lead stopped" || scenario == "lead ended" {
							now, err := stopRequestTime(ctx, tx)
							if err != nil {
								t.Fatal(err)
							}
							owner := actionOwner
							if err := svc.putStopIntent(ctx, tx, machine, worker.ID, worker.StartID, false, &owner, now); err != nil {
								t.Fatal(err)
							}
						}
						if scenario == "machine reconnects" {
							// A stored report arrives before the inventory that opens the machine's starts.
							commands := svc.commands
							binding, ok := commands.(accountStartBinding)
							if !ok {
								t.Fatal("The commands of the fixture bind no account.")
							}
							svc.commands = closedStarts{commands, binding}
							defer func() { svc.commands = commands }()
						}
						var changes []WorkerChange
						if scenario == "ordinary retry" || scenario == "machine reconnects" {
							if err := ExpectWorkerStart(ctx, tx, worker, "queued"); err != nil {
								t.Fatal(err)
							}
						}
						if scenario == "ordinary retry" || scenario == "machine reconnects" || scenario == "resumed retry" {
							svc.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, c WorkerChange) error { changes = append(changes, c); return nil })
							defer svc.RegisterWorkerChanges(nil)
						}
						report := &linkv1.AgentStartFailed{AgentId: worker.ID, StartId: worker.StartID, RunId: recordsID(t), Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED}
						if err := svc.ApplyAgentStartFailed(ctx, tx, machine, report); err != nil {
							t.Fatalf("Report was refused: %v", err)
						}
						var state, start string
						var open int
						if err := tx.QueryRow(ctx, "SELECT state,start_id,(SELECT count(*) FROM model_policy_attempts WHERE state IN ('prepared','uncertain','started')) FROM agents WHERE id=$1", worker.ID).Scan(&state, &start, &open); err != nil {
							t.Fatal(err)
						}
						if scenario == "resumed retry" {
							if len(changes) != 0 || start == worker.StartID || state != "starting" {
								t.Errorf("A resumed worker's retry reported a failure: %s, %v", state, changes)
							}
						} else if scenario == "ordinary retry" {
							if len(changes) != 0 {
								t.Errorf("A retry issued an early notice: %v", changes)
							}
							if err := svc.workerChanged(ctx, tx, worker.ID, WorkerChange{Kind: WorkerStarted}); err != nil {
								t.Fatal(err)
							}
							if len(changes) != 1 || changes[0].Kind != WorkerStarted || changes[0].RequestedStart != start || changes[0].QueuedStart != "queued" {
								t.Errorf("The retry lost its notice: %v", changes)
							}
							if start == worker.StartID || state != "starting" || open != 1 {
								t.Errorf("Missing control retry: %s %d", state, open)
							}
						} else if state != "failed" || start != worker.StartID || open != 0 {
							t.Errorf("Refusal lost: %s, %d open attempts", state, open)
						}
						if scenario == "machine reconnects" && (len(changes) != 1 || changes[0].RequestedStart != worker.StartID || changes[0].Kind != WorkerEnded) {
							t.Errorf("The terminal refusal lost its notice: %v", changes)
						}
						return rollback
					})
					if !errors.Is(err, rollback) {
						t.Fatal(err)
					}
				})
			}
		})
	}
}

// closedStarts is a machine whose inventory has not arrived after a new connection.
type closedStarts struct {
	CommandLink
	accountStartBinding
}

func (closedStarts) EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error) {
	return "", link.ErrAgentStartsNotReady
}
