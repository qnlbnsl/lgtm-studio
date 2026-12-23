package agents

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestRepeatLineStaysWithItsMessage checks the second review round of issue 194. A working lead has
// a message of full size that waits for its delivery, and seven older notices wait ahead of it. The
// machine restarts. The resume sends the seven notices and then the line of a possible repeat with
// the whole message, as one input, into the eight places of the queue. The machine restarts again
// before any delivery: the message is sent again with the line once, still as one input.
func TestRepeatLineStaysWithItsMessage(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	const ending = "Wait for my approval before making the change."
	large := strings.Repeat("Large message. ", (messageTextLimit-len(ending))/15) + ending
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, ownerMessage, large); err != nil {
			return err
		}
		for i := range 7 {
			if _, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text) VALUES ($1, $2, 'lgtm_studio', $3)`,
				lead.machine, lead.agent, "Older notice "+string(rune('1'+i))+"."); err != nil {
				return err
			}
		}
		return nil
	})
	marked := repeatLine + "\n" + large

	restart := func(agent reportLead) (reportLead, string) {
		t.Helper()
		oldRun, newRun := f.restartRunner(t)
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
		})
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.connected, agent.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
		})
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
		})
		resumed := agent
		resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
		return resumed, newRun
	}
	waitingTexts := func() []string {
		t.Helper()
		return storetest.Rows[string](t, f.observer, "SELECT text FROM agent_waiting_notices WHERE lead_id = $1 ORDER BY id", lead.agent)
	}

	resumed, run := restart(lead)
	if texts := waitingTexts(); len(texts) != 8 || texts[7] != marked {
		t.Fatalf("After the first restart %d notices wait, want the seven older ones and the marked message as one input.", len(texts))
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, resumed.started(run))
	})
	var steers []*linkv1.Steer
	for _, payload := range storetest.Rows[[]byte](t, f.observer, `
SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'steer' AND outcome IS NULL ORDER BY seq`, f.connected) {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal("A stored Steer could not be decoded.")
		}
		if command.GetSteer().GetStartId() == resumed.start {
			steers = append(steers, command.GetSteer())
		}
	}
	if len(steers) != 8 || steers[7].GetText() != marked || !strings.HasSuffix(steers[7].GetText(), ending) {
		t.Fatalf("The resumed start received %d steers, want eight with the line and the whole message as the last one.", len(steers))
	}
	if texts := waitingTexts(); len(texts) != 0 {
		t.Fatalf("%d notices still wait, want the line and its message sent together.", len(texts))
	}

	restart(resumed)
	found := 0
	for _, text := range waitingTexts() {
		if strings.HasSuffix(text, ending) {
			found++
			if text != marked {
				t.Error("After the second restart the message is not its whole text with the line once.")
			}
		}
	}
	if found != 1 {
		t.Fatalf("After the second restart the message waits %d times, want once.", found)
	}
}
