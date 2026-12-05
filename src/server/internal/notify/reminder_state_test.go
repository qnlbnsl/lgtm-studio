package notify

import "testing"

// TestReminderStateIsOneRead checks review round 2 of issue 1904: a reminder reads whether it is
// current and the counts of the open requests together, and it has no work when the count is zero,
// even while no newer reminder replaced it.
func TestReminderStateIsOneRead(t *testing.T) {
	if (reminderState{current: true}).live() {
		t.Fatal("A current reminder with no open request is live.")
	}
	if (reminderState{current: false, open: openRequests{agents: 1, requests: 1}}).live() {
		t.Fatal("A replaced reminder is live.")
	}
	if !(reminderState{current: true, open: openRequests{agents: 1, requests: 2}}).live() {
		t.Fatal("A current reminder with open requests is not live.")
	}
}
