package architecture

import (
	"context"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// turnEndsWith ends a turn of the agent with an outcome.
func (f *fixture) turnEndsWith(agentID string, outcome linkv1.TurnOutcome) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return f.svc.TurnEnded(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{AgentId: agentID, Outcome: outcome}}})
	})
}

// toolRefused reports that the runner refused a call of a tool of the agent by itself.
func (f *fixture) toolRefused(agentID, subject string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return f.svc.ThreadOutput(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
			AgentId: agentID, Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
			Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED, Subject: &subject}},
		}}})
	})
}

func TestTheJobSaysHowTheAgentStopped(t *testing.T) {
	t.Parallel()
	onBothStores(t, theJobSaysHowTheAgentStopped)
}

// theJobSaysHowTheAgentStopped tells apart the ways in which an agent leaves no plan: a reminder
// that could not reach it, a second turn without a plan after the reminder, a turn that the harness
// refused or that the account could not answer, and calls of tools that the runner refused. Each
// says so in the job's warnings and in the incomplete sentence of the graph, and a reminder goes
// only to an agent that can still answer.
func theJobSaysHowTheAgentStopped(t *testing.T, f *fixture) {
	ends := func(name string, run func(agent string), warning, sentence string, reminders int) {
		t.Helper()
		started := f.startJob(true, false)
		f.planning(started.GetId())
		agent := f.state(f.repo).GetAgentId()
		_, before := f.chats.counts()
		run(agent)
		job := f.ended(started.GetId())
		if !slices.Contains(job.warnings, warning) {
			t.Fatalf("%s: the warnings do not say how the agent stopped: %q", name, job.warnings)
		}
		if !strings.Contains(job.incompleteSentence, sentence) || !strings.Contains(f.state(f.repo).GetGraph().GetIncompleteSentence(), sentence) {
			t.Fatalf("%s: the incomplete sentence does not say %q: %q", name, sentence, job.incompleteSentence)
		}
		if _, after := f.chats.counts(); after-before != reminders {
			t.Fatalf("%s: %d reminders were sent, want %d", name, after-before, reminders)
		}
		f.chats.mu.Lock()
		f.chats.sendErr = nil
		f.chats.mu.Unlock()
	}

	ends("reminder lost", func(agent string) {
		f.chats.mu.Lock()
		f.chats.sendErr = ErrNoConversation
		f.chats.mu.Unlock()
		f.turnEnds(agent, f.machine)
	}, warnNoReminder, incompleteNoReminder, 0)

	ends("two turns", func(agent string) {
		f.turnEnds(agent, f.machine)
		f.until("the reminder is recorded", func() bool { return f.state(f.repo).GetJob().GetActivity() == activityNudged })
		f.turnEnds(agent, f.machine)
	}, warnNoPlan, incompleteNoPlan, 1)

	for outcome, sentence := range map[linkv1.TurnOutcome]string{
		linkv1.TurnOutcome_TURN_OUTCOME_REFUSED:       "The harness refused the agent's turn.",
		linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT:    "The agent's account is signed out of its harness.",
		linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT: "The agent's account has no usage left.",
		linkv1.TurnOutcome_TURN_OUTCOME_FAILED:        "The agent's turn errored.",
	} {
		ends(outcome.String(), func(agent string) { f.turnEndsWith(agent, outcome) }, warnTurnFailed, sentence, 0)
	}

	ends("refused tool", func(agent string) {
		f.toolRefused(agent, "Write web/app.ts")
		f.turnEnds(agent, f.machine)
		f.until("the reminder is recorded", func() bool { return f.state(f.repo).GetJob().GetActivity() == activityNudged })
		f.toolRefused(agent, "Run make")
		f.turnEnds(agent, f.machine)
	}, warnNoPlan, `The runner refused 2 of the agent's tool calls, the last one "Run make".`, 1)

	// A refused call of another agent's tool, or one outside a job, counts for nothing.
	f.toolRefused("agent-of-someone-else", "Write web/app.ts")
	if job := f.job(f.state(f.repo).GetJob().GetId()); job.toolsRefused != 2 {
		t.Fatalf("A refusal outside the job counted: %d", job.toolsRefused)
	}
}

func TestADescribingJobSaysHowTheAgentStopped(t *testing.T) {
	t.Parallel()
	onBothStores(t, aDescribingJobSaysHowTheAgentStopped)
}

// aDescribingJobSaysHowTheAgentStopped ends the describing step at once when the agent's turn
// did not finish, since asking it to continue cannot help, and names the refused tool calls.
func aDescribingJobSaysHowTheAgentStopped(t *testing.T, f *fixture) {
	scan, paths := largeScan(60)
	f.hub.set(func(h *fakeHub) { h.next = scan })
	f.engine.mu.Lock()
	f.engine.described = paths
	f.engine.mu.Unlock()
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result)
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	f.describe("agent-1", batch(paths[:20])...)
	_, before := f.chats.counts()
	f.toolRefused("agent-1", "Read secrets.env")
	f.turnEndsWith("agent-1", linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	job := f.ended(started.GetId())
	if _, after := f.chats.counts(); after != before {
		t.Fatalf("The agent without usage was asked to continue.")
	}
	if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL ||
		!strings.Contains(job.incompleteSentence, "The agent's account has no usage left.") ||
		!strings.Contains(job.incompleteSentence, `the last one "Read secrets.env"`) || !strings.Contains(job.incompleteSentence, "40 of 60") {
		t.Fatalf("The describing step does not say how the agent stopped: %v %q", job.analysis, job.incompleteSentence)
	}
}
