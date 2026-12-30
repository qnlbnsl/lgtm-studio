package agents

import (
	"testing"
	"time"
)

func TestStallSpan(t *testing.T) {
	t.Parallel()
	for stall, want := range map[time.Duration]string{
		time.Minute: "1 minute", 10 * time.Minute: "10 minutes", 2 * time.Second: "2 seconds", 90 * time.Second: "90 seconds",
	} {
		if got := StallSpan(stall); got != want {
			t.Fatalf("The stall of %s was written %q, want %q.", stall, got, want)
		}
	}
}
