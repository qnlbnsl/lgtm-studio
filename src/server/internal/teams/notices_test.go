package teams

import (
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// TestNoticeText checks the server's fixed text of each notice: a first line that names the worker,
// its role and what happened, and the worker's answer after an empty line.
func TestNoticeText(t *testing.T) {
	builder := webv1.AgentRole_AGENT_ROLE_BUILDER
	finished := agents.WorkerChange{Kind: agents.WorkerTurnEnded, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED}
	cases := []struct {
		name   string
		change agents.WorkerChange
		role   webv1.AgentRole
		answer string
		cut    bool
		want   string
	}{
		{"Finished", finished, builder, "done", false, "Builder 1 (builder) finished its turn.\n\ndone"},
		{"FinishedCut", finished, webv1.AgentRole_AGENT_ROLE_TEST_WRITER, "part",
			true, "Builder 1 (test writer) finished its turn. Its answer is cut after 4 kibibytes.\n\npart"},
		{"FinishedSilent", finished, builder, "", false, "Builder 1 (builder) finished its turn with no answer."},
		{"Cancelled", agents.WorkerChange{Kind: agents.WorkerTurnEnded, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED},
			webv1.AgentRole_AGENT_ROLE_REVIEWER, "", false, "Builder 1 (reviewer) ended its turn: the turn was cancelled."},
		{"Errored", agents.WorkerChange{Kind: agents.WorkerTurnEnded, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FAILED},
			builder, "", false, "Builder 1 (builder) ended its turn: the turn errored."},
		{"Stopped", agents.WorkerChange{Kind: agents.WorkerEnded, State: "stopped"}, builder, "", false, "Builder 1 (builder) stopped."},
		{"Failed", agents.WorkerChange{Kind: agents.WorkerEnded, State: "failed", FailureReason: "session_missing"},
			builder, "", false, "Builder 1 (builder) errored. " + FailureSentence("session_missing")},
		{"Stalled", agents.WorkerChange{Kind: agents.WorkerStalled}, builder, "", false, "Builder 1 (builder) has written nothing for 10 minutes."},
		{"Unknown", agents.WorkerChange{}, builder, "", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := noticeText(c.change, "Builder 1", c.role, c.answer, c.cut, 10*time.Minute); got != c.want {
				t.Fatalf("The notice was %q, want %q.", got, c.want)
			}
		})
	}
	if text := noticeText(agents.WorkerChange{Kind: agents.WorkerTurnEnded, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED},
		"Builder 1", builder, "answer", false, time.Minute); strings.Count(text, "\n\n") != 1 {
		t.Fatal("The answer did not follow the first line after one empty line.")
	}
	for stall, want := range map[time.Duration]string{
		time.Minute: "1 minute", 10 * time.Minute: "10 minutes", 2 * time.Second: "2 seconds", 90 * time.Second: "90 seconds",
	} {
		if got := stallSpan(stall); got != want {
			t.Fatalf("The stall of %s was written %q, want %q.", stall, got, want)
		}
	}
}
