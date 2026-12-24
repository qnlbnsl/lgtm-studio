package agents

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const survivalWaitingMessage = "Also update the changelog."

// TestAutomaticResume restarts the machine under a working lead with a message that waited for its
// delivery, and an idle worker. The recovery fails both with "machine restarted", marks them to be
// resumed, keeps the message waiting and tells the lead nothing. The inventory resumes the lead
// first, with the fixed message of a restart followed by the waiting message, and then the worker
// without a turn. The worker becomes idle and the lead working, and neither carries a loss. A new
// runner program that cannot keep the lead after the inventory resumes it at once.
func TestAutomaticResume(t *testing.T) {
	t.Parallel()
	f, notices := newSurvivalFixture(t)
	lead := f.leadReport
	worker := f.idleSurvivalWorker(t)
	item := f.waitingMessage(t, lead)

	oldRun, newRun := f.restartRunner(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
	})
	startsBefore := len(f.resumeStarts(t, f.connected))
	for _, ended := range []reportLead{worker, lead} {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.connected, ended.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
		})
	}

	t.Run("MarkedBeforeTheInventory", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		for name, agent := range map[string]reportLead{"lead": lead, "worker": worker} {
			record := f.record(t, agent.agent)
			if record.GetState() != webv1.AgentState_AGENT_STATE_FAILED ||
				record.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_MACHINE_RESTARTED || record.LostAt == nil {
				t.Errorf("The %s did not fail with machine restarted and a time of loss.", name)
			}
			if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2)`,
				agent.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MACHINE_RESTARTED)) {
				t.Errorf("The %s's thread does not say that the machine restarted.", name)
			}
		}
		if got := f.resumeMark(t, lead); got != "with_turn" {
			t.Errorf("The working lead is marked %q, want with_turn.", got)
		}
		if got := f.resumeMark(t, worker); got != "without_turn" {
			t.Errorf("The idle worker is marked %q, want without_turn.", got)
		}
		if notices.Load() != 0 {
			t.Error("The lead heard of a worker that resumes by itself.")
		}
		if !f.messageWaits(t, lead, item) {
			t.Error("The message that waited for its delivery was withheld, want it carried to the resume.")
		}
		if len(f.resumeStarts(t, f.connected)) != startsBefore {
			t.Error("An agent resumed before the inventory of the new runner.")
		}
	})

	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	starts := f.resumeStarts(t, f.connected)[startsBefore:]
	if len(starts) != 2 {
		t.Fatalf("The inventory queued %d starts, want the lead's and the worker's.", len(starts))
	}
	leadStart, workerStart := starts[0].GetStartAgent(), starts[1].GetStartAgent()
	resumedLead, resumedWorker := lead, worker
	resumedLead.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	resumedWorker.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", worker.agent)

	t.Run("LeadResumesWithATurn", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		if leadStart.GetAgentId() != lead.agent || leadStart.GetResumeSessionId() != "scripted-session" ||
			leadStart.GetGoal() != restartMessage+"\n\n"+repeatLine+"\n"+survivalWaitingMessage {
			t.Fatalf("The first start resumed %s with goal %q, want the lead's session with the fixed message and the waiting message.",
				leadStart.GetAgentId(), leadStart.GetGoal())
		}
		opening := int64(leadStart.GetOpeningTurn())
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = $2 AND turn = $2 AND kind = 'user'
    AND text = $3 AND origin = 'lgtm_studio' AND start_id = $4)`, lead.agent, opening, restartMessage, resumedLead.start) {
			t.Error("The resumed turn does not open with the fixed message of a restart from LGTM Studio.")
		}
		if !f.messageWaits(t, lead, item) {
			t.Error("The carried message left the queue before the start had it.")
		}
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, f.connected, resumedLead.started(newRun))
		})
		if f.messageWaits(t, lead, item) || storetest.Scalar[string](t, f.observer,
			"SELECT delivery FROM thread_items WHERE agent_id = $1 AND number = $2", lead.agent, item) != "steered" {
			t.Error("The start had the carried message, and the message still waits.")
		}
		record := f.record(t, lead.agent)
		if record.GetState() != webv1.AgentState_AGENT_STATE_WORKING || record.LostAt != nil || f.resumeMark(t, lead) != "" ||
			!storetest.Scalar[bool](t, f.observer, "SELECT active_turn = $2 FROM agents WHERE id = $1", lead.agent, opening) {
			t.Error("The resumed lead is not working on its opening turn without a loss and a mark.")
		}
	})

	t.Run("WorkerResumesWithoutATurn", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		if workerStart.GetAgentId() != worker.agent || workerStart.GetResumeSessionId() != "scripted-session" ||
			workerStart.GetGoal() != "" || workerStart.GetOpeningTurn() != 0 {
			t.Fatalf("The second start resumed %s with goal %q and opening turn %d, want the worker's session without a message.",
				workerStart.GetAgentId(), workerStart.GetGoal(), workerStart.GetOpeningTurn())
		}
		users := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND kind = 'user'", worker.agent)
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, f.connected, resumedWorker.started(newRun))
		})
		record := f.record(t, worker.agent)
		if record.GetState() != webv1.AgentState_AGENT_STATE_IDLE || record.LostAt != nil || f.resumeMark(t, worker) != "" {
			t.Error("The resumed worker is not idle without a loss and a mark.")
		}
		if users != 1 {
			t.Errorf("The worker's thread holds %d messages after the resume, want only its task.", users)
		}
		if notices.Load() != 0 {
			t.Error("The lead heard of the worker that resumed by itself.")
		}
	})

	t.Run("RunnerUpdatedAfterTheInventory", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", f.connected)
			return err
		})
		before := len(f.resumeStarts(t, f.connected))
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.connected, resumedLead.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED))
		})
		starts := f.resumeStarts(t, f.connected)
		if len(starts) != before+1 || starts[before].GetStartAgent().GetAgentId() != lead.agent ||
			starts[before].GetStartAgent().GetGoal() != restartMessage {
			t.Fatal("A lead that a new runner program could not keep did not resume at once with the fixed message.")
		}
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2)`,
			lead.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_UPDATED)) {
			t.Error("The lead's thread does not say that a new runner program could not keep it.")
		}
		if f.record(t, lead.agent).LostAt != nil || f.resumeMark(t, lead) != "" {
			t.Error("The lead resumed by itself but kept its loss or its mark.")
		}
	})
}

// TestAutomaticResumeRefused restarts the machine while the harness is described as signed out.
// The inventory arrives first while the start gate is closed, and every mark waits. When the gate
// is open, the automatic resume is refused: the agents stay failed with "machine restarted" and
// their loss, the waiting message is marked as not delivered, and the lead hears of its worker.
func TestAutomaticResumeRefused(t *testing.T) {
	t.Parallel()
	f, notices := newSurvivalFixture(t)
	lead := f.leadReport
	worker := f.idleSurvivalWorker(t)
	item := f.waitingMessage(t, lead)
	_, newRun := f.restartRunner(t)
	for _, ended := range []reportLead{worker, lead} {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.connected, ended.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
		})
	}
	startsBefore := len(f.resumeStarts(t, f.connected))

	f.gate.closed.Store(true)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	if f.resumeMark(t, lead) != "with_turn" || f.resumeMark(t, worker) != "without_turn" || notices.Load() != 0 {
		t.Fatal("A closed start gate cleared a mark or told the lead of its worker, want every mark to wait.")
	}

	f.gate.closed.Store(false)
	f.signOut(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	if len(f.resumeStarts(t, f.connected)) != startsBefore {
		t.Fatal("A start was queued while the harness was signed out.")
	}
	for name, agent := range map[string]reportLead{"lead": lead, "worker": worker} {
		record := f.record(t, agent.agent)
		if record.GetState() != webv1.AgentState_AGENT_STATE_FAILED ||
			record.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_MACHINE_RESTARTED ||
			record.LostAt == nil || f.resumeMark(t, agent) != "" {
			t.Errorf("The %s is not failed with machine restarted and its loss, without a mark.", name)
		}
	}
	if f.messageWaits(t, lead, item) || storetest.Scalar[string](t, f.observer,
		"SELECT delivery FROM thread_items WHERE agent_id = $1 AND number = $2", lead.agent, item) != "not_delivered" {
		t.Error("The waiting message of a lead whose resume was refused was not marked as not delivered.")
	}
	if notices.Load() != 1 {
		t.Errorf("The lead heard of %d ends of workers, want the one worker whose resume was refused.", notices.Load())
	}
}

// TestAutomaticResumeWaitsForSignInCheck restarts the machine after the token of a refused sign-in
// was replaced. The stored check still says signed out, so the inventory asks for a new one and
// every mark waits. The answer decides: a working token resumes both agents, and a check without an
// answer leaves them failed (issue 2577).
func TestAutomaticResumeWaitsForSignInCheck(t *testing.T) {
	t.Parallel()
	for _, works := range []bool{true, false} {
		t.Run(map[bool]string{true: "Works", false: "NoAnswer"}[works], func(t *testing.T) {
			t.Parallel()
			f, notices := newSurvivalFixture(t)
			lead := f.leadReport
			worker := f.idleSurvivalWorker(t)
			storetest.Exec(t, f.observer, `CREATE TABLE IF NOT EXISTS sign_ins(id text PRIMARY KEY, registry_id text, secret_changed_at timestamptz)`)
			account := storetest.Scalar[string](t, f.observer, "SELECT sign_in_id FROM agents WHERE id = $1", lead.agent)
			storetest.Exec(t, f.observer, "INSERT INTO sign_ins(id, registry_id, secret_changed_at) VALUES ($1, '', now() - interval '1 minute')", account)
			storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id = $1 WHERE id = $2", account, worker.agent)
			var check string
			var checks int
			f.service.signIns.CheckSecret = func(ctx context.Context, tx *store.Tx, commands CommandLink, machineID, id string) (bool, error) {
				if id != account {
					t.Errorf("The machine was asked to check %s, want the agent's sign-in.", id)
				}
				checks++
				var err error
				check, err = commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{Action: &linkv1.Command_DescribeHarness{
					DescribeHarness: &linkv1.DescribeHarness{Harness: "claude", SignInId: &id}}}, time.Minute)
				return err == nil, err
			}
			described := storetest.Scalar[[]byte](t, f.observer, "SELECT result FROM harness_choices WHERE machine_id = $1", f.connected)
			_, newRun := f.restartRunner(t)
			for _, ended := range []reportLead{worker, lead} {
				f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentEnded(ctx, tx, f.connected, ended.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
				})
			}
			before := len(f.resumeStarts(t, f.connected))
			f.signOut(t)
			// A second inventory finds the check on its way and asks for no other.
			for range 2 {
				f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
					return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
				})
			}
			if checks != 1 || f.resumeMark(t, lead) != "with_turn" || f.resumeMark(t, worker) != "without_turn" || notices.Load() != 0 {
				t.Fatalf("The machine was asked for %d checks, want one check for which every mark waits.", checks)
			}

			if works {
				storetest.Exec(t, f.observer, "UPDATE harness_choices SET result = $2 WHERE machine_id = $1", f.connected, described)
			}
			storetest.Exec(t, f.observer, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", f.connected)
			storetest.Exec(t, f.observer, "UPDATE link_commands SET outcome = 'timed_out', finished_at = now(), payload = NULL WHERE id = $1", check)
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return f.service.SettleDescription(ctx, tx, link.Settlement{MachineID: f.connected, Outcome: link.OutcomeTimedOut,
					Command: &linkv1.Command{Id: check, Action: &linkv1.Command_DescribeHarness{
						DescribeHarness: &linkv1.DescribeHarness{Harness: "claude", SignInId: &account}}}})
			})
			want := before
			if works {
				want += 2
			}
			if got := len(f.resumeStarts(t, f.connected)); got != want || checks != 1 || f.resumeMark(t, lead) != "" || f.resumeMark(t, worker) != "" {
				t.Fatalf("The settled check left %d starts and %d checks, want %d starts, one check and no mark.", got, checks, want)
			}
		})
	}
}

type survivalFixture struct {
	*workersFixture
	gate *gatedResumeCommands
}

// gatedResumeCommands closes the start gate for a StartAgent while closed is set, as Link does
// while the machine's cleanup or inventory is pending.
type gatedResumeCommands struct {
	resumeCommandFixture
	closed atomic.Bool
}

func (g *gatedResumeCommands) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if command.GetStartAgent() != nil && g.closed.Load() {
		return "", link.ErrAgentStartsNotReady
	}
	return g.resumeCommandFixture.EnqueueCommand(ctx, tx, machine, command, ttl)
}

// newSurvivalFixture makes the workers fixture with a start gate that the test can close, and
// counts the ends of workers that reach their lead.
func newSurvivalFixture(t *testing.T) (*survivalFixture, *atomic.Int64) {
	t.Helper()
	f := &survivalFixture{workersFixture: newWorkersFixture(t, 8)}
	// The directly seeded lead ran with the same account the fixture
	// advertises for its workers. A real start records that account.
	account, ok, err := f.service.signIns.Preferred(t.Context(), f.observer, f.connected, "claude")
	if err != nil || !ok {
		t.Fatal("missing survival fixture account", err)
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$2,sign_in_revision=$3 WHERE id=$1",
		f.leadReport.agent, account.ID, account.Revision)
	f.gate = &gatedResumeCommands{resumeCommandFixture: resumeCommandFixture{f.commands}}
	f.service.commands = f.gate
	notices := new(atomic.Int64)
	f.service.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
		if change.Kind == WorkerEnded {
			notices.Add(1)
		}
		return nil
	})
	return f, notices
}

// idleSurvivalWorker starts a worker of the fixture's lead whose first turn has ended.
func (f *survivalFixture) idleSurvivalWorker(t *testing.T) reportLead {
	t.Helper()
	started, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	turn := storetest.Scalar[int64](t, f.observer, "SELECT active_turn FROM agents WHERE id = $1", worker.agent)
	f.turnEnd(t, worker, worker.run, uint64(turn), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if f.record(t, worker.agent).GetState() != webv1.AgentState_AGENT_STATE_IDLE {
		t.Fatal("The fixture's worker did not become idle.")
	}
	return worker
}

// waitingMessage steers a message into the working lead's turn, which waits for its delivery.
func (f *survivalFixture) waitingMessage(t *testing.T, lead reportLead) int64 {
	t.Helper()
	var delivered DeliveredMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		delivered, err = f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, ownerMessage, survivalWaitingMessage)
		return err
	})
	item := int64(delivered.Item)
	if !f.messageWaits(t, lead, item) {
		t.Fatal("The fixture's message does not wait for its delivery.")
	}
	return item
}

func (f *survivalFixture) messageWaits(t *testing.T, lead reportLead, item int64) bool {
	t.Helper()
	return storetest.Scalar[bool](t, f.observer,
		"SELECT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND item = $2)", lead.agent, item)
}

func (f *survivalFixture) resumeMark(t *testing.T, agent reportLead) string {
	t.Helper()
	return storetest.Scalar[string](t, f.observer, "SELECT coalesce(resume_mark, '') FROM agents WHERE id = $1", agent.agent)
}

// signOut describes the machine's harness as signed out.
func (f *survivalFixture) signOut(t *testing.T) {
	t.Helper()
	result, err := proto.Marshal(&webv1.HarnessChoice{Result: &webv1.HarnessChoice_Description{
		Description: &webv1.HarnessDescription{SignedIn: false},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE harness_choices SET result = $2 WHERE machine_id = $1", f.connected, result)
		return err
	})
}
