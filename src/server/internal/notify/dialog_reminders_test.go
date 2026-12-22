package notify_test

import (
	"testing"
	"time"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// waitAtDialog records an interactive agent whose program waits at a shown dialog since the
// fixture's clock.
func (f *fixture) waitAtDialog(id string) {
	f.t.Helper()
	f.exec([]store.ChangeRef{{Topic: "agents", Key: id, Change: store.Saved}}, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, last_turn,
    holds_folder, last_item_number, thread_revision, state_thread_revision,
    terminal_state, terminal_dialog_text, terminal_waiting_since, terminal_dialog_shown)
VALUES ($1, $1 || '-project', 'machine', 'Builder 1', 'claude', 3, 'idle', $1 || '-start', 1, false, 1, 1, 1,
    5, 'Do you trust the files in this folder?', $2, true)`, id, time.Now().Add(time.Duration(f.offset.Load())))
}

// closeDialog closes the agent's dialog.
func (f *fixture) closeDialog(id string) {
	f.t.Helper()
	f.exec([]store.ChangeRef{{Topic: "agents", Key: id, Change: store.Saved}}, `
UPDATE agents SET terminal_state = 3, terminal_dialog_text = NULL, terminal_waiting_since = NULL, terminal_dialog_shown = false
WHERE id = $1`, id)
}

// TestOwnerRemindersCountDialogs checks decision 4 of issue 1931: an agent that waits at a dialog
// of its program counts in the owner's reminders with the times of a request, an agent with an
// open request counts by the request alone, and the reminders end when the dialog closes.
func TestOwnerRemindersCountDialogs(t *testing.T) {
	t.Parallel()
	f := newLimitedFixture(t, "notify_dialog_reminders", true, 15*time.Minute, time.Hour)
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL, lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
	f.waitAtDialog("dialog-agent")

	f.offset.Store(int64(14 * time.Minute))
	f.requireReminders(0, "14 minutes after the dialog")
	f.offset.Store(int64(16 * time.Minute))
	first := f.waitFor("The first reminder of the dialog", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 1 && got[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_SENT
	})
	if n := reminders(first)[0]; n.GetTitle() != "1 agent waits for an answer to 1 dialog." || n.GetEvent() != lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION {
		t.Fatalf("The reminder of the dialog is %v.", n)
	}

	// The agent also asks a question: it counts by the request, and the reminder counts one agent.
	f.askQuestionOf("dialog-agent", "q1", "Which colour?")
	f.offset.Store(int64(16*time.Minute + 61*time.Minute))
	f.waitFor("The second reminder", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 2 && got[0].GetTitle() == "1 agent waits for an answer to 1 request."
	})

	// The request closes and the dialog closes: no reminder follows.
	f.closeRequest("q1")
	f.closeDialog("dialog-agent")
	f.offset.Store(int64(5 * time.Hour))
	f.requireReminders(2, "With no wait open")
}

// TestDialogKeepsTheReminderOfARequest checks review round 1, finding 6: an open question and a
// dialog of another agent make one reminder, on the times of issue 1904, as the question that the
// request makes it, with both counts.
func TestDialogKeepsTheReminderOfARequest(t *testing.T) {
	t.Parallel()
	f := newLimitedFixture(t, "notify_dialog_with_request", true, 15*time.Minute, time.Hour)
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL, lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
	f.askQuestion("q1", "Which colour?")
	f.waitAtDialog("dialog-agent")
	const title = "2 agents wait for an answer to 1 request and 1 dialog."

	f.offset.Store(int64(14 * time.Minute))
	f.requireReminders(0, "14 minutes after both waits began")
	f.offset.Store(int64(16 * time.Minute))
	first := f.waitFor("The first reminder", func(list []*lgtmv1.Notification) bool { return len(reminders(list)) == 1 })
	if n := reminders(first)[0]; n.GetTitle() != title || n.GetEvent() != lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION {
		t.Fatalf("The first reminder is %q as %v, want %q as a question.", n.GetTitle(), n.GetEvent(), title)
	}
	f.offset.Store(int64(16*time.Minute + 59*time.Minute))
	f.requireReminders(1, "59 minutes after the first reminder")
	f.offset.Store(int64(16*time.Minute + 61*time.Minute))
	second := f.waitFor("The second reminder", func(list []*lgtmv1.Notification) bool { return len(reminders(list)) == 2 })
	if n := reminders(second)[0]; n.GetTitle() != title || n.GetEvent() != lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION {
		t.Fatalf("The second reminder is %q as %v, want %q as a question.", n.GetTitle(), n.GetEvent(), title)
	}
}
