package agents

import "testing"

// TestAgentThreadWindowSendsOlderSaves checks that the thread watch also sends a save of an item
// outside its window. The website takes only the save's revision, so it keeps an older page as it
// read it, and a later state at that revision still reaches the composer (review rv-int, finding 5).
func TestAgentThreadWindowSendsOlderSaves(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	// Items 1 to 501: the window holds the newest 500, from item 2.
	seedThreadWatchWindow(t, f, 500, "Answer", "Goal", "", false)
	watch := serveThreadWatch(t, f.leadRecordsFixture, nil, nil)
	position := uint64(recordsFeedHead(t, f.observer))
	stream := watch.open(t, f.agentID, watch.credential)
	requireThreadSnapshot(t, nextThreadFrame(t, stream), position, 501, true, 2, 501)

	inside := seedThreadWatchSave(t, f, f.agentID, 501, 502, "A change inside the window", false)
	requireThreadSave(t, nextThreadFrame(t, stream), inside, 501, 502, "A change inside the window")
	// The change outside the window is the thread's last save, as a tool that ends before the turn does.
	outside := seedThreadWatchSave(t, f, f.agentID, 1, 503, "A change outside the window", false)
	frame := nextThreadFrame(t, stream)
	if item := frame.GetSaved(); item == nil || frame.GetPosition().GetValue() != outside ||
		item.GetNumber() != 1 || item.GetThreadRevision() != 503 {
		t.Fatalf("The watch sent item %d at revision %d, want the save of item 1 at revision 503.",
			item.GetNumber(), item.GetThreadRevision())
	}
}
