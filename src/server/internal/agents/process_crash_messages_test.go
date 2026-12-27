package agents

import (
	"context"
	"testing"
	"time"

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
)

func TestProcessCrashPendingInput(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"recovered", "refused", "exhausted", "disabled", "disabled later", "expired", "removed", "missing assignment"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f, _ := newSurvivalFixture(t)
			watch := &v1.StallWatch{On: scenario != "disabled", CrashRestarts: 1}
			f.service.SetStallHooks(StallHooks{
				Watch: func(context.Context, machines.Querier) (*v1.StallWatch, error) { return watch, nil },
			})
			worker, observed := crashMessageWorker(t, f)
			// An answer to an idle agent has no queue row. The following
			// steering message already waits when the process dies.
			request := recordsID(t)
			f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
				if _, err := AppendRequestItem(ctx, tx, worker.agent, 1, request); err != nil {
					return err
				}
				if err := f.service.ApplyTurnEnded(ctx, tx, worker.machine, &linkv1.TurnEnded{
					AgentId: worker.agent, StartId: worker.start, RunId: worker.run, Turn: 1,
					Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: observed,
				}); err != nil {
					return err
				}
				return f.service.SendOwnerAnswer(ctx, tx, worker.machine, worker.agent, request, "Proceed.")
			})
			answer := storetest.Scalar[int64](t, f.observer, "SELECT number FROM thread_items WHERE answered_request_id=$1", request)
			if f.messageWaits(t, worker, answer) {
				t.Fatal("Expected a direct prompt before the crash.")
			}
			item := f.waitingMessage(t, worker)
			if scenario == "missing assignment" {
				storetest.Exec(t, f.observer, "UPDATE model_policy_assignments SET start_id=$2 WHERE agent_id=$1", worker.agent, recordsID(t))
			}
			f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, worker.machine,
					worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
			})
			if !f.messageWaits(t, worker, item) || !f.messageWaits(t, worker, answer) || f.resumeMark(t, worker) != "" {
				t.Fatal("The crash report must leave both messages in the queue.")
			}
			now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
			switch scenario {
			case "recovered":
				f.gate.closed.Store(true)
				f.sweepAt(t, now)
				if !f.messageWaits(t, worker, item) || !f.messageWaits(t, worker, answer) {
					t.Fatal("A temporary start gate settled a message.")
				}
				f.gate.closed.Store(false)
			case "refused":
				storetest.Exec(t, f.observer, "UPDATE model_policy_assignments SET start_id=$2 WHERE agent_id=$1", worker.agent, recordsID(t))
			case "exhausted":
				storetest.Exec(t, f.observer, `
INSERT INTO agent_crash_restarts (agent_id, failed_start_id, at, resumed_start_id) VALUES ($1,$2,$3,$4)`,
					worker.agent, recordsID(t), now, worker.start)
			case "disabled later":
				watch.On = false
			case "expired":
				now = now.Add(crashWindow)
			case "removed":
				f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.RemoveMachine(ctx, tx, worker.machine)
				})
				if f.messageWaits(t, worker, item) || f.messageWaits(t, worker, answer) {
					t.Fatal("Removing a machine stranded messages waiting for crash recovery.")
				}
				return
			}
			f.sweepAt(t, now)
			if scenario == "recovered" {
				start := f.lastStart(t)
				if start.GetResumeSessionId() != "scripted-session" || start.GetGoal() != crashRestartMessage ||
					!storetest.Scalar[bool](t, f.observer, `
SELECT count(*)=2 AND bool_and(a.state='starting' AND a.start_id<>$3 AND w.start_id=a.start_id AND t.start_id=a.start_id
    AND NOT w.dispatched AND w.sends=1 AND t.delivery='sent') AND bool_or(t.answered_request_id=$5)
FROM agents a JOIN agent_waiting_messages w ON w.agent_id=a.id
JOIN thread_items t ON t.agent_id=a.id AND t.number=w.item WHERE a.id=$1 AND w.item IN ($2,$4)`,
						worker.agent, item, worker.start, answer, request) {
					t.Fatal("The saved session did not inherit both items with their original send counts.")
				}
				next := worker
				next.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", worker.agent)
				f.apply(t, next.machine, func(ctx context.Context, tx *store.Tx) error {
					started := next.started(next.run)
					started.ObservedSelection = &v1.ModelObservedSelection{
						ResolutionId: start.GetLaunchPolicy().GetResolutionId(),
						Selection:    observed.Selection,
						Placement:    start.GetLaunchPolicy().GetPlacement(),
					}
					if err := f.service.ApplyAgentStarted(ctx, tx, next.machine, started); err != nil {
						return err
					}
					return f.service.ApplyTurnEnded(ctx, tx, next.machine, &linkv1.TurnEnded{
						AgentId: next.agent, StartId: next.start, RunId: next.run, Turn: start.GetOpeningTurn(),
						Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: started.ObservedSelection,
					})
				})
				prompts := f.agentCommands(t, next, link.CommandPrompt)
				if len(prompts) != 2 || prompts[1].GetPrompt().GetStartId() != next.start ||
					prompts[1].GetPrompt().GetTurn() != uint64(answer) || prompts[1].GetPrompt().GetText() != sentRepeatLine+"\nProceed." {
					t.Fatal("The replacement did not retry the answer first as a possible repeat.")
				}
				return
			}
			f.sweepAt(t, now.Add(time.Second))
			if len(f.resumeStarts(t, worker.machine)) != 1 {
				t.Fatal("An ineligible crash queued another start.")
			}
			if !f.messageWaits(t, worker, item) || !f.messageWaits(t, worker, answer) || !storetest.Scalar[bool](t, f.observer, `
SELECT count(*)=2 AND bool_and(delivery='sent' AND start_id=$3) AND
    NOT EXISTS (SELECT FROM thread_items WHERE agent_id=$1 AND note_kind=$5)
FROM thread_items WHERE agent_id=$1 AND number IN ($2,$4)`, worker.agent, item, worker.start, answer,
				v1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED) {
				t.Fatal("Without a restart both messages must wait for the owner's Resume.")
			}
			f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
				_, err := f.service.resumeAgent(ctx, tx, worker.agent, "")
				return err
			})
			if start := f.lastStart(t); len(f.resumeStarts(t, worker.machine)) != 2 || start.GetGoal() != carryOnMessage ||
				!storetest.Scalar[bool](t, f.observer, `
SELECT count(*)=2 AND bool_and(w.start_id=a.start_id AND a.start_id<>$2 AND NOT w.dispatched) FROM agents a
JOIN agent_waiting_messages w ON w.agent_id=a.id WHERE a.id=$1`, worker.agent, worker.start) {
				t.Fatalf("The owner's Resume opened with %q, or its start did not take both messages.", start.GetGoal())
			}
		})
	}
}

func crashMessageWorker(t *testing.T, f *survivalFixture) (reportLead, *v1.ModelObservedSelection) {
	t.Helper()
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	const model = "gpt-6.1-sol"
	f.selectionDescription(t, "codex", map[string][]string{model: {"medium", "high"}}, model)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true,
		Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
			return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{
				MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: 1,
				Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true,
				Models: []md.AdvertisedModel{{ModelID: model, Canonical: model, Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}},
			}}}, nil
		},
	}))
	worker, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER,
		Task: workerTestTask, InLeadCheckout: true, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND,
		Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "A bounded parser change."})
	if err != nil {
		t.Fatal(err)
	}
	report := f.workerReport(t, worker)
	started := report.started(report.run)
	started.ModelId, started.EffortId = &worker.ModelID, &worker.EffortID
	r := worker.Resolution
	started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement}
	f.apply(t, report.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, report.machine, started)
	})
	return report, started.ObservedSelection
}
