package agents

import "testing"

// TestAgentThreadWindowSkipsOlderSaves checks that the thread watch sends no save for an item
// outside its window, so the website keeps an older page as it read it.
func TestAgentThreadWindowSkipsOlderSaves(t *testing.T) {
	f := newThreadOutputFixture(t)
	// Items 1 to 501: the window holds the newest 500, from item 2.
	seedThreadWatchWindow(t, f, 500, "Answer", "Goal", "", false)
	watch := serveThreadWatch(t, f.leadRecordsFixture, nil, nil)
	position := uint64(recordsFeedHead(t, f.observer))
	stream := watch.open(t, f.agentID, watch.credential)
	requireThreadSnapshot(t, nextThreadFrame(t, stream), position, 501, true, 2, 501)

	seedThreadWatchSave(t, f, f.agentID, 1, 502, "A change outside the window", false)
	inside := seedThreadWatchSave(t, f, f.agentID, 501, 503, "A change inside the window", false)
	requireThreadSave(t, nextThreadFrame(t, stream), inside, 501, 503, "A change inside the window")
}
