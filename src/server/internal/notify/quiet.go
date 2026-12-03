package notify

import (
	"strconv"
	"strings"
	"time"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// parseClock reads a time of day as HH:MM and returns its minute of the day.
func parseClock(value string) (int, bool) {
	hours, minutes, ok := strings.Cut(value, ":")
	if !ok || len(hours) != 2 || len(minutes) != 2 {
		return 0, false
	}
	h, err := strconv.Atoi(hours)
	if err != nil || h < 0 || h > 23 {
		return 0, false
	}
	m, err := strconv.Atoi(minutes)
	if err != nil || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// validTimeZone accepts a name of the IANA time zone database.
func validTimeZone(name string) bool {
	if name == "" || name == "Local" || len(name) > 64 {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// InQuiet reports whether at falls in the quiet hours. The window starts at its start and ends
// before its end, in its time zone, and passes midnight when the start is later than the end. A
// window whose start equals its end is empty. Quiet hours that are off, or that a stored record
// cannot read, are never in force.
func InQuiet(quiet *lgtmv1.QuietHours, at time.Time) bool {
	if !quiet.GetOn() {
		return false
	}
	start, okStart := parseClock(quiet.GetStart())
	end, okEnd := parseClock(quiet.GetEnd())
	location, err := time.LoadLocation(quiet.GetTimeZone())
	if !okStart || !okEnd || err != nil || quiet.GetTimeZone() == "" {
		return false
	}
	local := at.In(location)
	minute := local.Hour()*60 + local.Minute()
	switch {
	case start < end:
		return start <= minute && minute < end
	case start > end:
		return minute >= start || minute < end
	default:
		return false
	}
}

// urgent events bypass quiet hours when the bypass is on: an agent that failed, and an account near
// its limit.
func urgent(event lgtmv1.NotifyEvent) bool {
	return event == lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED || event == lgtmv1.NotifyEvent_NOTIFY_EVENT_ACCOUNT_LIMIT
}

// holds reports whether a notification of the event that is made at the time is held.
func holds(quiet *lgtmv1.QuietHours, event lgtmv1.NotifyEvent, at time.Time) bool {
	return InQuiet(quiet, at) && !(quiet.GetUrgentBypass() && urgent(event))
}
