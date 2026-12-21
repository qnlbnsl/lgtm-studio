package link

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestCoveredResultsSettleByStagedEventNumber holds issue 1769. A raised mark covers several staged
// results in one write. The link hands them to their owner by staged event number and then by
// sequence. Here a prompt is enqueued before the cancellation of its turn, but the client staged
// the cancellation at an earlier event, so the owner receives the cancellation first. A stop staged
// at the same event as the cancellation and enqueued after it follows the cancellation.
func TestCoveredResultsSettleByStagedEventNumber(t *testing.T) {
	t.Parallel()
	const (
		agent = "019abcde-0001-7000-8000-000000000001"
		start = "019abcde-0002-7000-8000-000000000002"
	)
	f := newPresenceFixture(t, nil)
	m := f.machine(t, bytes.Repeat([]byte{9}, 32), "covered result order")
	f.approve(t, m.ID)
	stream := f.admit(t, m.ID, 1)

	prompt := seedSettlementCommand(t, f, m.ID, stream.ID, &linkv1.Command{Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
		AgentId: agent, StartId: start, Turn: 3, Text: "Continue the change.",
	}}}, time.Minute)
	cancel := seedSettlementCommand(t, f, m.ID, stream.ID, &linkv1.Command{Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: agent, StartId: start, Turn: 3,
	}}}, time.Minute)
	stop := seedSettlementCommand(t, f, m.ID, stream.ID, &linkv1.Command{Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: agent, StartId: start,
	}}}, time.Minute)
	seedJoinedStage(t, f, prompt.id, "done", 7)
	seedJoinedStage(t, f, cancel.id, "done", 5)
	seedJoinedStage(t, f, stop.id, "interrupted", 5)

	type received struct {
		id     string
		number uint64
	}
	var got []received
	record := func(_ context.Context, _ *store.Tx, settlement Settlement) error {
		var number uint64
		if settlement.LastEventNumber != nil {
			number = *settlement.LastEventNumber
		}
		got = append(got, received{settlement.Command.GetId(), number})
		return nil
	}
	if err := f.state.RegisterPart(PartHooks{CommandSettled: map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
		CommandPrompt: record, CommandCancelTurn: record, CommandStopAgent: record,
	}}); err != nil {
		t.Fatal("The fixture owner could not register its settlement routes.")
	}

	// The same run reconnects and acknowledges event 8, which raises the mark over both stages at once.
	reconnected, err := f.state.BecomeCurrent(t.Context(), m.ID, fixtureStreamID(t), presenceAddress,
		RunAnnouncement{ID: m.ID, FirstEventNumber: 1, AcknowledgedEventNumber: 8, LastEventNumber: 8})
	if err != nil || reconnected.Mark != 8 {
		t.Fatal("The reconnect did not raise the mark to the acknowledged event 8.")
	}
	want := []received{{cancel.id, 5}, {stop.id, 5}, {prompt.id, 7}}
	if !slices.Equal(got, want) {
		t.Errorf("The owner received %d covered results out of their staged order. Want the cancellation, the stop and then the prompt.", len(got))
	}
}
