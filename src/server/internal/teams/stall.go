package teams

import (
	"strconv"
	"time"
)

// stallNotice is the notice of a worker that is working and has stored no output for the stall's
// time. The Agents part's sweep notices the stall, once in each turn, and does not wake the worker.
func stallNotice(who string, stall time.Duration) string {
	return who + " has written nothing for " + stallSpan(stall) + "."
}

// stallSpan writes the stall's time in whole minutes, or in seconds when it is shorter than a
// minute or not a whole number of minutes.
func stallSpan(stall time.Duration) string {
	if stall >= time.Minute && stall%time.Minute == 0 {
		minutes := int64(stall / time.Minute)
		if minutes == 1 {
			return "1 minute"
		}
		return strconv.FormatInt(minutes, 10) + " minutes"
	}
	seconds := max(int64(stall/time.Second), 1)
	if seconds == 1 {
		return "1 second"
	}
	return strconv.FormatInt(seconds, 10) + " seconds"
}
