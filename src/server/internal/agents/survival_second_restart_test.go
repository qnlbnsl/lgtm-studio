package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestAutomaticResumeAfterASecondRestart restarts the machine twice: the second time while the
// automatic resumes of a working lead and an idle worker are still in their setup. The client
// reports both resumed starts as failed with "machine restarted". The next inventory resumes both
// again in their saved sessions: the lead with the fixed message of a restart, and the worker
// without a turn. Neither starts over with its original goal or task (review conform2 of full
// survival, finding m1).
func TestAutomaticResumeAfterASecondRestart(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	worker := f.idleSurvivalWorker(t)

	restart := func() string {
		oldRun, newRun := f.restartClient(t)
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
		})
		return newRun
	}
	inventory := func() []*linkv1.StartAgent {
		before := len(f.resumeStarts(t, f.connected))
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
		})
		var starts []*linkv1.StartAgent
		for _, command := range f.resumeStarts(t, f.connected)[before:] {
			starts = append(starts, command.GetStartAgent())
		}
		return starts
	}

	firstRun := restart()
	for _, ended := range []reportLead{worker, lead} {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.connected, ended.ended(firstRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
		})
	}
	if starts := inventory(); len(starts) != 2 {
		t.Fatalf("The first inventory queued %d starts, want the lead's and the worker's.", len(starts))
	}

	// The machine restarts again before either resumed start reported AgentStarted.
	secondRun := restart()
	for _, agent := range []reportLead{worker, lead} {
		startID := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", agent.agent)
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, f.connected, &linkv1.AgentStartFailed{
				AgentId: agent.agent, StartId: startID, RunId: secondRun,
				Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED,
			})
		})
	}
	for name, agent := range map[string]reportLead{"lead": lead, "worker": worker} {
		record := f.record(t, agent.agent)
		if record.GetState() != webv1.AgentState_AGENT_STATE_FAILED ||
			record.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_MACHINE_RESTARTED {
			t.Fatalf("The %s's resumed start did not fail with machine restarted.", name)
		}
		if record.GetResumeOpensNewSession() {
			t.Errorf("The %s's record says that its resume opens a new session, want its saved session.", name)
		}
	}
	if got := f.resumeMark(t, lead); got != "with_turn" {
		t.Errorf("The lead is marked %q after the second restart, want with_turn.", got)
	}
	if got := f.resumeMark(t, worker); got != "without_turn" {
		t.Errorf("The worker is marked %q after the second restart, want without_turn.", got)
	}

	starts := inventory()
	if len(starts) != 2 {
		t.Fatalf("The second inventory queued %d starts, want the lead's and the worker's.", len(starts))
	}
	leadStart, workerStart := starts[0], starts[1]
	if leadStart.GetAgentId() != lead.agent || leadStart.GetResumeSessionId() != "scripted-session" ||
		leadStart.GetGoal() != restartMessage {
		t.Errorf("The second resume of the lead started session %q with goal %q, want its saved session with the fixed message of a restart.",
			leadStart.GetResumeSessionId(), leadStart.GetGoal())
	}
	if workerStart.GetAgentId() != worker.agent || workerStart.GetResumeSessionId() != "scripted-session" ||
		workerStart.GetGoal() != "" || workerStart.GetOpeningTurn() != 0 {
		t.Errorf("The second resume of the worker started session %q with goal %q and opening turn %d, want its saved session without a turn.",
			workerStart.GetResumeSessionId(), workerStart.GetGoal(), workerStart.GetOpeningTurn())
	}
}
