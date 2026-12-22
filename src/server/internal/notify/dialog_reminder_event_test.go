package notify_test

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// askPermissionOf records an open permission request of an agent of the project, asked at the
// test's clock.
func (f *fixture) askPermissionOf(agentID, id string) {
	f.t.Helper()
	body, err := proto.Marshal(&linkv1.PermissionAsked{})
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec([]store.ChangeRef{{Topic: "requests", Key: id, Change: store.Saved}}, `
INSERT INTO requests (id, agent_id, project_id, machine_id, start_id, run_id, turn, number, thread_item, asked_at, kind, body, action)
VALUES ($1, $3, 'project', 'machine', 'start', 'run', 1, 1, 1, $4, 'permission', $2, 1)`, id, body, agentID,
		time.Now().Add(time.Duration(f.offset.Load())))
}

// TestDialogMakesNoReminderBesideAnUnremindedRequest is the reviewer's case of review round 2,
// finding 5, of issue 1931: with question reminders on and approval reminders off, an open
// permission request makes no reminder, and a dialog of another agent beside it does not make one
// either, at the first time or at the repeat.
func TestDialogMakesNoReminderBesideAnUnremindedRequest(t *testing.T) {
	t.Parallel()
	f := newLimitedFixture(t, "notify_dialog_beside_permission", true, 15*time.Minute, time.Hour)
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
	f.askPermissionOf("lead", "p1")
	f.waitAtDialog("dialog-agent")

	f.offset.Store(int64(16 * time.Minute))
	f.requireReminders(0, "16 minutes after a permission request and a dialog, with approval reminders off")
	f.offset.Store(int64(16*time.Minute + 61*time.Minute))
	f.requireReminders(0, "At the repeat, with approval reminders off")

	// The permission request closes: the dialog alone makes its question reminder.
	f.closeRequest("p1")
	f.offset.Store(int64(16*time.Minute + 62*time.Minute))
	got := f.waitFor("The reminder of the dialog alone", func(list []*lgtmv1.Notification) bool { return len(reminders(list)) == 1 })
	if n := reminders(got)[0]; n.GetTitle() != "1 agent waits for an answer to 1 dialog." || n.GetEvent() != lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION {
		t.Fatalf("The reminder of the dialog alone is %q as %v.", n.GetTitle(), n.GetEvent())
	}
}
