package notify

import (
	"testing"
	"time"
)

// TestReminderStateIsOneRead checks review round 2 of issue 1904: a reminder reads whether it is
// current and the counts of the open requests together, and it has no work when the count is zero,
// even while no newer reminder replaced it.
func TestReminderStateIsOneRead(t *testing.T) {
	t.Parallel()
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

// TestReminderRetryPastTheRepeatIsReplaced checks review round 2 of issue 1904: a retry of a
// reminder that waited past the repeat does not leave, because the next reminder is due, whichever
// of the two the dispatcher reaches first.
func TestReminderRetryPastTheRepeatIsReplaced(t *testing.T) {
	t.Parallel()
	made := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	state := reminderState{current: true, created: made, open: openRequests{agents: 1, requests: 1}}
	if !state.sendable(made.Add(59*time.Minute), time.Hour) {
		t.Fatal("A retry within the repeat may not leave.")
	}
	if state.sendable(made.Add(61*time.Minute), time.Hour) {
		t.Fatal("A retry past the repeat may leave beside the next reminder.")
	}
}
