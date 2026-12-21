package link

import (
	"context"
	"sync/atomic"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestStoredHandoffMarkerIsNotWrittenAgain holds issue 1787. A send whose handoff marker an earlier
// turn already stored does not mark the row again. It sends in its first transaction, so it never
// reaches the pause that follows a handoff commit.
func TestStoredHandoffMarkerIsNotWrittenAgain(t *testing.T) {
	t.Parallel()
	action := sprintFiveActionCases()[1]
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "stored handoff marker")
	f.approve(t, m.ID)
	newDeliveryAudit(t, f.presenceFixture)
	registerDeliveryParts(t, f.state)
	_, stream := openReadyDelivery(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t))
	queued := enqueueDelivery(t, f, m.ID, "marked prompt", action.action, action.ttl)
	command := claimAt(t, f.presenceFixture, m.ID, stream, &commandCursor{})
	if command.GetId() != queued.id || command.GetAttempt() != 1 {
		t.Fatal("The ready stream did not claim the queued prompt as its first attempt.")
	}
	// An earlier turn committed the marker and then lost its transport write.
	outboxFixtureExec(t, f.obs, `UPDATE link_commands SET handoff_started = true WHERE id = $1`, queued.id)

	var pauses, writes atomic.Int32
	ctx := context.WithValue(t.Context(), afterCommandHandoffKey{}, func(context.Context, *linkv1.Command) error {
		pauses.Add(1)
		return nil
	})
	sent, err := f.state.sendClaimed(ctx, m.ID, stream, command, func(context.Context) error {
		writes.Add(1)
		return nil
	})
	if err != nil || !sent || writes.Load() != 1 {
		t.Fatalf("The marked prompt was not sent once: sent=%t, %d transport writes, error %v.", sent, writes.Load(), err)
	}
	if pauses.Load() != 0 {
		t.Error("The send marked an already marked handoff again and took a second transaction.")
	}
	requireHandoff(t, f.presenceFixture, queued.id, true, true)
}
