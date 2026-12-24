package linktest

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPairedStackSlots(t *testing.T) {
	t.Parallel()
	for processors, want := range map[int]int{1: 1, 4: 1, 8: 2, 12: 3, 80: 3} {
		if got := cap(newStackSlots(processors)); got != want {
			t.Errorf("%d processors allowed %d stacks, want %d", processors, got, want)
		}
	}
	slots := newStackSlots(1)
	t.Run("owner", func(t *testing.T) {
		// Serial. The next check observes the release by this test's cleanup.
		if err := slots.acquire(t, t.Context()); err != nil {
			t.Fatal(err)
		}
		queued, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		if err := slots.acquire(t, queued); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a queued stack returned %v after its deadline", err)
		}
		t.Cleanup(func() {
			if len(slots) != 1 {
				t.Error("the stack released its slot before server cleanup")
			}
		})
	})
	if len(slots) != 0 {
		t.Fatal("the stack did not release its slot")
	}
	if err := slots.acquire(t, t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestFixtureWaitBudget(t *testing.T) {
	t.Parallel()
	if got := waitBudget(30*time.Minute, 5*time.Second); got <= 5*time.Second {
		t.Errorf("a long test deadline left only %v for a loaded fixture", got)
	}
	if got := waitBudget(3*time.Second, 15*time.Second); got <= 0 || got >= 3*time.Second {
		t.Errorf("a short test deadline left %v for a wait before cleanup", got)
	}
	if got := waitBudget(-time.Second, 15*time.Second); got != 0 {
		t.Errorf("an expired test still allowed a wait of %v", got)
	}
}
