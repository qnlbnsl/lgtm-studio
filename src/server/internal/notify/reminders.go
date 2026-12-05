package notify

import (
	"context"
	"strconv"
	"strings"
	"time"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The owner's reminders of open requests, issue 1904. The owner decided on 2026-12-04 that an open
// request reminds the owner through the carriers of notifications 15 minutes after it opened, and
// again every 60 minutes while any request stays open. One reminder counts the agents that wait and
// their open requests, and quiet hours hold it as they hold any notification that is not urgent.
//
// The reminders keep no state of their own. A reminder is a notification whose source key is
// reminderKey, so the next one is due:
//
//   - ReminderFirst after the oldest open request opened, when no reminder came after that, and
//   - otherwise ReminderRepeat after the newest reminder.
const (
	reminderKey = "reminder"
	// reminderRoute is the home page, which lists the open requests.
	reminderRoute = "/home"
	// reminderStaleReason is why a reminder did not leave.
	reminderStaleReason = "A newer reminder replaced it, or no request waits."
)

// openRequests is what the reminders read of the open requests and of the dialogs at which
// interactive agents wait.
type openRequests struct {
	agents      int
	requests    int
	dialogs     int
	oldest      time.Time
	permissions bool
	questions   bool
}

// waits returns the number of open requests and dialogs.
func (o openRequests) waits() int { return o.requests + o.dialogs }

// openWaits are the open requests, and the shown dialog of each interactive agent that has no open
// request, which the owner answers in the agent's terminal (issue 1931): an agent with an open
// request counts by the request and not a second time by its dialog. Its columns are the agent,
// when the wait began, and its kind: permission, question or dialog.
const openWaits = `(
    SELECT agent_id, asked_at AS began, CASE WHEN kind = 'question' THEN 'question' ELSE 'permission' END AS kind
    FROM requests WHERE open
    UNION ALL
    SELECT a.id, a.terminal_waiting_since, 'dialog' FROM agents a
    WHERE a.terminal_dialog_shown AND a.state NOT IN ('stopped', 'failed')
        AND NOT EXISTS (SELECT FROM requests q WHERE q.open AND q.agent_id = a.id)
) AS w`

// readOpenRequests reads the open requests and dialogs: how many, of how many agents, since when,
// and of which kinds.
func readOpenRequests(ctx context.Context, q Querier) (openRequests, error) {
	var open openRequests
	var oldest *time.Time
	err := q.QueryRow(ctx, `
SELECT count(DISTINCT agent_id), count(*) FILTER (WHERE kind <> 'dialog'), count(*) FILTER (WHERE kind = 'dialog'),
    min(began), coalesce(bool_or(kind = 'permission'), false), coalesce(bool_or(kind = 'question'), false)
FROM `+openWaits).Scan(&open.agents, &open.requests, &open.dialogs, &oldest, &open.permissions, &open.questions)
	if oldest != nil {
		open.oldest = *oldest
	}
	return open, err
}

// newestReminder returns when the newest reminder was made, or the zero time.
func newestReminder(ctx context.Context, q Querier) (time.Time, error) {
	var at *time.Time
	err := q.QueryRow(ctx, `SELECT max(created_at) FROM notifications WHERE source_key = $1`, reminderKey).Scan(&at)
	if at == nil {
		return time.Time{}, err
	}
	return *at, err
}

// reminderDue returns when the next reminder is due, given the open requests and the newest
// reminder, and false when no request is open.
func reminderDue(open openRequests, newest time.Time, first, repeat time.Duration) (time.Time, bool) {
	if open.agents == 0 {
		return time.Time{}, false
	}
	if newest.Before(open.oldest) {
		return open.oldest.Add(first), true
	}
	return newest.Add(repeat), true
}

// reminderTitle counts the agents that wait and their open requests, as in "2 agents wait for an
// answer to 3 requests.". Review finding 7 of issue 1904. The dialogs at which agents wait in
// their terminals are counted after the requests, as in "2 agents wait for an answer to 1 request
// and 1 dialog." (issue 1931).
func reminderTitle(open openRequests) string {
	waits := strconv.Itoa(open.agents) + " agents wait"
	if open.agents == 1 {
		waits = "1 agent waits"
	}
	var asked []string
	if open.requests > 0 || open.dialogs == 0 {
		asked = append(asked, counted(open.requests, "request"))
	}
	if open.dialogs > 0 {
		asked = append(asked, counted(open.dialogs, "dialog"))
	}
	return waits + " for an answer to " + strings.Join(asked, " and ") + "."
}

// counted writes a count with its noun, as in "1 request" and "3 requests".
func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// reminderEvent is the event that a reminder is made as: an approval when a permission request is
// open and approvals are on, and otherwise a question when a question is open and questions are on.
// A dialog at which an agent waits decides the event only when no request is open, as a question,
// which is how the website shows it, or else as an approval (issue 1931, review rounds 1 and 2): an
// open request whose event is off makes no reminder, with or without a dialog beside it. With
// neither, no reminder is made.
func reminderEvent(settings *lgtmv1.NotificationSettings, open openRequests) (lgtmv1.NotifyEvent, bool) {
	approvals := eventOn(settings, lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL)
	questions := eventOn(settings, lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION)
	switch {
	case open.permissions && approvals:
		return lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL, true
	case open.questions && questions:
		return lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, true
	case open.requests > 0:
		return 0, false
	case open.dialogs > 0 && questions:
		return lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, true
	case open.dialogs > 0 && approvals:
		return lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL, true
	}
	return 0, false
}

// remind makes the reminder that is due, if one is. A read comes first, because most looks of the
// dispatcher find no reminder due. The dispatcher of the one server makes the reminders.
func (s *Service) remind(ctx context.Context) error {
	due := func(ctx context.Context, q Querier, settings *lgtmv1.NotificationSettings, now time.Time) (openRequests, lgtmv1.NotifyEvent, bool, error) {
		open, err := readOpenRequests(ctx, q)
		if err != nil {
			return open, 0, false, err
		}
		event, on := reminderEvent(settings, open)
		if !on {
			return open, 0, false, nil
		}
		newest, err := newestReminder(ctx, q)
		if err != nil {
			return open, 0, false, err
		}
		at, ok := reminderDue(open, newest, s.limits.ReminderFirst, s.limits.ReminderRepeat)
		return open, event, ok && !now.Before(at), nil
	}
	found := false
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		settings, err := Read(ctx, tx)
		if err != nil {
			return err
		}
		_, _, found, err = due(ctx, tx, settings, s.now())
		return err
	}); err != nil || !found {
		return err
	}
	pending := false
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		pending = false
		settings, err := readDispatchSettings(ctx, tx)
		if err != nil {
			return err
		}
		now := s.now()
		open, event, ok, err := due(ctx, tx, settings, now)
		if err != nil || !ok {
			return err
		}
		pending, err = insert(ctx, tx, settings, candidate{
			event: event, sourceID: reminderKey + "/" + now.UTC().Format(time.RFC3339Nano), sourceKey: reminderKey,
			title: reminderTitle(open), route: reminderRoute,
		}, now)
		return err
	})
	if err == nil && pending {
		s.Wake()
	}
	return err
}

// reminderState is what a reminder reads of the open requests and of newer reminders, in one
// statement, so that one snapshot answers both. Review round 2 of issue 1904.
type reminderState struct {
	// current is false when a newer reminder replaced this one.
	current bool
	// created is when the reminder was made.
	created time.Time
	open    openRequests
}

// live reports whether the reminder still has work: no newer reminder replaced it, and a request
// is still open.
func (r reminderState) live() bool {
	return r.current && r.open.waits() > 0
}

// sendable reports whether an attempt of the reminder may leave at now: it is live, and the next
// reminder is not due yet. A retry that waited past the repeat is replaced by the next reminder,
// whichever of the two the dispatcher reaches first.
func (r reminderState) sendable(now time.Time, repeat time.Duration) bool {
	return r.live() && now.Before(r.created.Add(repeat))
}

// readReminderState reads, in one statement, whether a newer reminder replaced the reminder of the
// source and the counts of the open requests.
func readReminderState(ctx context.Context, q Querier, sourceID string) (reminderState, error) {
	var state reminderState
	err := q.QueryRow(ctx, `
SELECT NOT EXISTS (
    SELECT 1 FROM notifications n JOIN notifications m ON m.source_key = $1 AND m.source_id = $2
    WHERE n.source_key = $1 AND n.created_at > m.created_at),
    coalesce((SELECT created_at FROM notifications WHERE source_key = $1 AND source_id = $2), '-infinity'),
    count(DISTINCT agent_id), count(*) FILTER (WHERE kind <> 'dialog'), count(*) FILTER (WHERE kind = 'dialog')
FROM `+openWaits, reminderKey, sourceID).Scan(&state.current, &state.created, &state.open.agents, &state.open.requests, &state.open.dialogs)
	return state, err
}

// reminderOpen reports whether a reminder still has work: a request is still open, and no newer
// reminder replaced it.
func reminderOpen(ctx context.Context, q Querier, sourceID string) (bool, error) {
	state, err := readReminderState(ctx, q, sourceID)
	return state.live(), err
}

// refreshReminder checks a reminder whose attempt is claimed at now: it reports false when a newer
// reminder replaced it, when the next reminder is due, or when no request waits, and otherwise sets
// its title to the count of now, in the history as well. Whether it is current and its counts come
// from one read.
func refreshReminder(ctx context.Context, tx *store.Tx, d *due, sourceID string, now time.Time, repeat time.Duration) (bool, error) {
	state, err := readReminderState(ctx, tx, sourceID)
	if err != nil || !state.sendable(now, repeat) {
		return false, err
	}
	title := reminderTitle(state.open)
	if title == d.title {
		return true, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE notifications SET title = $2 WHERE id = $1`, d.id, title); err != nil {
		return false, err
	}
	d.title = title
	return true, recordNotification(tx, d.id, store.Saved)
}
