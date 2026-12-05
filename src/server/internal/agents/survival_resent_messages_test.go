package agents

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestAutomaticResumeResendsLargeMessages restarts the machine under a working lead with two
// messages that waited for their delivery. The first does not fit beside the fixed message of a
// restart, and the second would. Neither is marked as not delivered, and the second does not pass
// the first: the opening message holds only the fixed message, and once the resumed start reports
// AgentStarted, both are sent again as messages of their own, in their order and with their origin.
// The line that says it may be a repeat begins the second. It does not fit beside the first, so it
// goes before it as a message of its own, and the first arrives whole, with its last bytes.
func TestAutomaticResumeResendsLargeMessages(t *testing.T) {
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	const ending = "Wait for my approval before making the change."
	large := strings.Repeat("Large message. ", (messageTextLimit-len(ending))/15) + ending
	texts := []string{large, survivalWaitingMessage}
	items := make([]int64, 0, len(texts))
	for _, text := range texts {
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			delivered, err := f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, ownerMessage, text)
			items = append(items, int64(delivered.Item))
			return err
		})
	}
	for _, item := range items {
		if !f.messageWaits(t, lead, item) {
			t.Fatal("A message of the fixture does not wait for its delivery.")
		}
	}

	oldRun, newRun := f.restartClient(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
	})
	startsBefore := len(f.resumeStarts(t, f.connected))
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, lead.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
	})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	starts := f.resumeStarts(t, f.connected)[startsBefore:]
	if len(starts) != 1 {
		t.Fatalf("The inventory queued %d starts, want the lead's.", len(starts))
	}
	if goal := starts[0].GetStartAgent().GetGoal(); goal != restartMessage {
		t.Errorf("The resumed start opens with %d bytes, want only the fixed message of a restart.", len(goal))
	}
	for _, item := range items {
		if f.messageWaits(t, lead, item) || storetest.Scalar[string](t, f.observer,
			"SELECT coalesce(delivery, 'sent') FROM thread_items WHERE agent_id = $1 AND number = $2", lead.agent, item) != "sent" {
			t.Errorf("Message %d still waits or was marked as not delivered.", item)
		}
	}
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2)`,
		lead.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED)) {
		t.Error("The lead's thread says that a message was not delivered.")
	}

	resumed := lead
	resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, resumed.started(newRun))
	})
	opening := int64(starts[0].GetStartAgent().GetOpeningTurn())
	payloads := storetest.Rows[[]byte](t, f.observer, `
SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'steer' AND outcome IS NULL ORDER BY seq`, f.connected)
	var sent []*linkv1.Steer
	for _, payload := range payloads {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal("A stored Steer could not be decoded.")
		}
		if steer := command.GetSteer(); steer.GetStartId() == resumed.start {
			sent = append(sent, steer)
		}
	}
	// Issue 194, review round 1: the line has its own allowance, and no message loses its end.
	want := []string{repeatNextLine, large, repeatLine + "\n" + survivalWaitingMessage}
	if len(sent) != len(want) {
		t.Fatalf("The resumed start received %d messages after its opening message, want %d.", len(sent), len(want))
	}
	if !strings.HasSuffix(sent[1].GetText(), ending) {
		t.Error("The large message that was sent again lost its last bytes.")
	}
	for i, steer := range sent {
		if steer.GetText() != want[i] || steer.GetTurn() != uint64(opening) || int64(steer.GetItem()) <= opening {
			t.Errorf("Message %d after the opening one is not %.80q in the opening turn.", i+1, want[i])
		}
		origin := "owner"
		if i == 0 {
			origin = "lgtm_studio"
		}
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = $2 AND kind = 'user' AND origin = $4
    AND start_id = $3)`, lead.agent, int64(steer.GetItem()), resumed.start, origin) {
			t.Errorf("Message %d that was sent again does not have the origin %s in the resumed start.", i+1, origin)
		}
	}
	if i, j, k := sent[0].GetItem(), sent[1].GetItem(), sent[2].GetItem(); i >= j || j >= k {
		t.Error("The messages that were sent again lost their order.")
	}
}
