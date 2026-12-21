package link

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestUnsealedInventoryRequiresOwnerRoles holds issue 1794. Before the seal, an unrelated registration
// with an inventory callback does not take the place of a missing Projects participant: the write
// refuses before the first callback, with no acknowledgement, mark, readiness or outbox wake.
func TestUnsealedInventoryRequiresOwnerRoles(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "unrelated inventory participant")
	f.approve(t, m.ID)
	agents, projects := sprintFiveRegistrationParts()
	newInventoryJournal(t, f.presenceFixture)
	entered := 0
	count := func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error {
		entered++
		return nil
	}
	agents.AgentStartsApplied = journalInventoryHook("agents", count)
	projects.AgentStartsApplied, projects.InventoryRole = nil, InventoryNone
	unrelated := PartHooks{AgentStartsApplied: journalInventoryHook("unrelated", count)}
	registerSprintFiveTestParts(t, f.state, agents, projects, unrelated)
	_, stream := openInventoryPeer(t, f, inventoryWire(t, f), m.ID, key, fixtureStreamID(t), 1, 0, 0, 0)

	head := f.head(t)
	acks := 0
	mark, err := f.svc.dispatch(t.Context(), m.ID, stream, receivedFrame{request: eventFrame(inventoryEvent(1))},
		func(*linkv1.OpenResponse) error {
			acks++
			return nil
		})
	if err == nil || mark != 0 || acks != 0 {
		t.Error("The inventory write with an unrelated participant in place of Projects was acknowledged.")
	}
	if entered != 0 {
		t.Errorf("The refused inventory write entered %d callbacks, want none.", entered)
	}
	requireRejectedInventoryWrite(t, f.presenceFixture, m.ID, stream, head)
	requireInventoryReady(t, f.presenceFixture, m.ID, false)
}
