package notify_test

import (
	"fmt"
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
	t.Parallel()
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
	if n := reminders(first)[0]; n.GetTitle() != reminderTitleOf(1, 1) || n.GetEvent() != lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION {
		t.Fatalf("The first reminder is %v.", n)
	}
	if got := f.ntfy.messages(); len(got) != 2 || got[1].Title != reminderTitleOf(1, 1) || got[1].Click != publicAddress+"/#/home" {
		t.Fatalf("The stand-in took %+v.", got)
	}

	// A second agent asks twice. The next reminder comes 60 minutes after the first and counts both
	// agents and their three requests.
	f.askQuestionOf("worker-1", "q2", "Which font?")
	f.askQuestionOf("worker-1", "q2b", "Which size?")
	f.offset.Store(int64(16*time.Minute + 50*time.Minute))
	f.requireReminders(1, "50 minutes after the first reminder")
	f.offset.Store(int64(16*time.Minute + 61*time.Minute))
	f.waitFor("The second reminder", func(list []*lgtmv1.Notification) bool {
		got := reminders(list)
		return len(got) == 2 && got[0].GetTitle() == reminderTitleOf(2, 3)
	})

	// With no request open, no reminder comes.
	f.closeRequest("q1")
	f.closeRequest("q2")
	f.closeRequest("q2b")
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
	t.Parallel()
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

// sentReminders are the reminders that the stand-in took.
func (f *fixture) sentReminders() []received {
	var sent []received
	for _, m := range f.ntfy.messages() {
		if m.Click == publicAddress+"/#/home" {
			sent = append(sent, m)
		}
	}
	return sent
}

// TestStaleReminderIsNotSent checks review finding 4 of issue 1904: a reminder is checked when its
// attempt is claimed, a retry included. A retry after the last request closed is not sent, a retry
// that a newer reminder replaced is not sent, and a reminder names the waiting agents as they are
// when it leaves.
func TestStaleReminderIsNotSent(t *testing.T) {
	t.Parallel()
	t.Run("closed", func(t *testing.T) {
		t.Parallel()
		f := newLimitedFixture(t, "notify_reminder_closed", true, 15*time.Minute, time.Hour, time.Hour)
		f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
		f.askQuestion("q1", "Ship it?")
		f.waitFor("The question's delivery", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
		f.ntfy.setRefusals(1)
		f.offset.Store(int64(16 * time.Minute))
		f.waitFor("The reminder's failed attempt", func(list []*lgtmv1.Notification) bool {
			got := reminders(list)
			return len(got) == 1 && len(got[0].GetDeliveries()) == 1
		})
		f.closeRequest("q1")
		f.offset.Store(int64(16*time.Minute + 61*time.Minute))
		f.waitFor("The end of the retry", func(list []*lgtmv1.Notification) bool {
			got := reminders(list)
			return len(got) == 1 && len(got[0].GetDeliveries()) == 2
		})
		if sent := f.sentReminders(); len(sent) != 0 {
			t.Fatalf("The stand-in took %+v after the last request closed.", sent)
		}
	})
	t.Run("replaced", func(t *testing.T) {
		t.Parallel()
		f := newLimitedFixture(t, "notify_reminder_replaced", true, 15*time.Minute, time.Hour, 2*time.Hour)
		f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
		f.askQuestion("q1", "Ship it?")
		f.waitFor("The question's delivery", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
		f.ntfy.setRefusals(1)
		f.offset.Store(int64(16 * time.Minute))
		f.waitFor("The reminder's failed attempt", func(list []*lgtmv1.Notification) bool {
			got := reminders(list)
			return len(got) == 1 && len(got[0].GetDeliveries()) == 1
		})
		// After a restart, the next reminder is due before the retry of the failed one.
		f.offset.Store(int64(16*time.Minute + 3*time.Hour))
		f.waitFor("The newer reminder and the end of the retry", func(list []*lgtmv1.Notification) bool {
			got := reminders(list)
			return len(got) == 2 && got[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_SENT && len(got[1].GetDeliveries()) == 2
		})
		if sent := f.sentReminders(); len(sent) != 1 {
			t.Fatalf("The stand-in took %d reminders %+v, want the newer one alone.", len(sent), sent)
		}
	})
	t.Run("count", func(t *testing.T) {
		t.Parallel()
		f := newLimitedFixture(t, "notify_reminder_count", true, 15*time.Minute, time.Hour)
		now := time.Now().UTC()
		quiet := &lgtmv1.QuietHours{On: true, Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(30 * time.Minute).Format("15:04"), TimeZone: "UTC"}
		f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, quiet)
		f.askQuestion("q1", "Ship it?")
		f.askQuestionOf("worker-1", "q2", "Which font?")
		f.offset.Store(int64(16 * time.Minute))
		f.waitFor("The held reminder", func(list []*lgtmv1.Notification) bool { return len(reminders(list)) == 1 })
		f.closeRequest("q2")
		f.offset.Store(int64(40 * time.Minute))
		list := f.waitFor("The reminder at the end of quiet hours", func(list []*lgtmv1.Notification) bool {
			got := reminders(list)
			return len(got) == 1 && got[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_SENT
		})
		sent := f.sentReminders()
		if len(sent) != 1 || sent[0].Title != reminderTitleOf(1, 1) || reminders(list)[0].GetTitle() != reminderTitleOf(1, 1) {
			t.Fatalf("The stand-in took %+v and the history shows %v, want the count of the one agent that still waits.", sent, reminders(list))
		}
	})
}

// reminderTitleOf is the title of a reminder of the agents that wait with their open requests.
func reminderTitleOf(agents, requests int) string {
	waits, asked := fmt.Sprintf("%d agents wait", agents), fmt.Sprintf("%d requests", requests)
	if agents == 1 {
		waits = "1 agent waits"
	}
	if requests == 1 {
		asked = "1 request"
	}
	return waits + " for an answer to " + asked + "."
}
