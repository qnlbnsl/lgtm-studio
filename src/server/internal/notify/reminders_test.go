package notify_test

import (
	"testing"
	"time"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// reminders keeps the owner's reminders of open requests, which link to the home page.
func reminders(list []*lgtmv1.Notification) []*lgtmv1.Notification {
	var kept []*lgtmv1.Notification
	for _, n := range list {
		if n.GetRoute() == "/home" {
			kept = append(kept, n)
		}
	}
	return kept
}

// requireReminders fails unless the history holds the reminders after a pause of the dispatcher.
func (f *fixture) requireReminders(want int, when string) []*lgtmv1.Notification {
	f.t.Helper()
	time.Sleep(200 * time.Millisecond)
	if got := reminders(f.list()); len(got) != want {
		f.t.Fatalf("%s, the history holds %d reminders %v, want %d.", when, len(got), got, want)
	}
	return reminders(f.list())
}

// TestOwnerReminders checks the owner's reminders of issue 1904 with the test's clock: the first
// comes 15 minutes after the oldest open request opened, the next 60 minutes after the last one,
// each counts the agents that wait, and none comes while no request is open.
func TestOwnerReminders(t *testing.T) {
	f := newLimitedFixture(t, "notify_reminders", true, 15*time.Minute, time.Hour)
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
	f.askQuestion("q1", "Which colour should the bell be?")
	f.waitFor("The question's delivery", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))

	f.offset.Store(int64(14 * time.Minute))
	f.requireReminders(0, "14 minutes after the question")
	f.offset.Store(int64(16 * time.Minute))
	first := f.waitFor("The first reminder", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 1 && got[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_SENT
	})
	if n := reminders(first)[0]; n.GetTitle() != "1 agent waits for an answer." || n.GetEvent() != lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION {
		t.Fatalf("The first reminder is %v.", n)
	}
	if got := f.ntfy.messages(); len(got) != 2 || got[1].Title != "1 agent waits for an answer." || got[1].Click != publicAddress+"/#/home" {
		t.Fatalf("The stand-in took %+v.", got)
	}

	// A second agent asks. The next reminder comes 60 minutes after the first and counts both.
	f.askQuestionOf("worker-1", "q2", "Which font?")
	f.offset.Store(int64(16*time.Minute + 50*time.Minute))
	f.requireReminders(1, "50 minutes after the first reminder")
	f.offset.Store(int64(16*time.Minute + 61*time.Minute))
	f.waitFor("The second reminder", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 2 && got[0].GetTitle() == "2 agents wait for an answer."
	})

	// With no request open, no reminder comes.
	f.closeRequest("q1")
	f.closeRequest("q2")
	f.offset.Store(int64(5 * time.Hour))
	f.requireReminders(2, "With no request open")

	// A request that opens later waits its own first 15 minutes.
	f.askQuestion("q3", "Ship it?")
	f.requireReminders(2, "Right after a new question")
	f.offset.Store(int64(5*time.Hour + 16*time.Minute))
	f.waitFor("The reminder of the new question", func(list []*lgtmv1.Notification) bool { return len(reminders(list)) == 3 })
}

// TestOwnerRemindersInQuietHours checks that quiet hours hold a reminder as any notification that
// is not urgent, and that their end sends only the newest reminder while a request still waits.
func TestOwnerRemindersInQuietHours(t *testing.T) {
	f := newLimitedFixture(t, "notify_reminders_quiet", true, 15*time.Minute, time.Hour)
	now := time.Now().UTC()
	quiet := &lgtmv1.QuietHours{On: true, Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(90 * time.Minute).Format("15:04"),
		TimeZone: "UTC"}
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, quiet)
	f.askQuestion("q1", "Held question")

	f.offset.Store(int64(16 * time.Minute))
	f.waitFor("The first held reminder", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 1 && got[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_HELD
	})
	f.offset.Store(int64(80 * time.Minute))
	f.waitFor("The second held reminder", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 2 && got[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_HELD
	})
	if got := f.ntfy.messages(); len(got) != 0 {
		t.Fatalf("The stand-in took %+v during quiet hours.", got)
	}

	// Quiet hours end before the next reminder is due.
	f.offset.Store(int64(100 * time.Minute))
	list := f.waitFor("The end of quiet hours", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 2 && got[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_SENT &&
			len(got[1].GetDeliveries()) == 2
	})
	if older := reminders(list)[1]; older.GetState() != lgtmv1.DeliveryState_DELIVERY_STATE_HELD ||
		older.GetDeliveries()[1].GetReason() != "A newer reminder replaced it, or no request waits." {
		t.Fatalf("The older reminder is %v.", older)
	}
	reminded := 0
	for _, m := range f.ntfy.messages() {
		if m.Click == publicAddress+"/#/home" {
			reminded++
		}
	}
	if reminded != 1 {
		t.Fatalf("The stand-in took %d reminders, want the newest alone: %+v.", reminded, f.ntfy.messages())
	}
}
