// Package testtime budgets real-time observations in tests that share a host.
package testtime

import (
	"testing"
	"time"
)

// Wait leaves room for other observations and cleanup. A longer package
// timeout gives each missing event up to one minute. With -timeout=0 the
// original allowance still bounds a stalled fixture.
func Wait(t *testing.T, minimum time.Duration) time.Duration {
	if deadline, ok := t.Deadline(); ok {
		return allowance(time.Until(deadline), minimum)
	}
	return minimum
}

func allowance(left, minimum time.Duration) time.Duration {
	return max(0, min(left/2, max(minimum, min(left/30, time.Minute))))
}

// Prompt budgets a single nonblocking operation. Keep the limit short so a
// regression that waits for an unrelated timeout remains visible.
func Prompt(t *testing.T, minimum time.Duration) time.Duration {
	if deadline, ok := t.Deadline(); ok {
		left := time.Until(deadline)
		return max(0, min(left/2, max(minimum, min(left/500, 2*time.Second))))
	}
	return minimum
}
