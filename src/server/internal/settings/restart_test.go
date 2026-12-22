package settings

import (
	"sync/atomic"
	"testing"
	"time"
)

// A restart stops the server once, and ends the process with status 75 no earlier than its delay.
func TestRestarterEndsOnce(t *testing.T) {
	t.Parallel()
	var stops atomic.Int32
	exits := make(chan int, 2)
	r := NewRestarter(func() { stops.Add(1) }, func(code int) { exits <- code })
	r.grace, r.delay, r.drain = time.Millisecond, 50*time.Millisecond, 10*time.Millisecond
	began := time.Now()
	r.Restart()
	r.Restart()
	select {
	case code := <-exits:
		if code != ExitRestart || time.Since(began) < r.delay {
			t.Fatalf("The restart ended with %d after %v.", code, time.Since(began))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("The restart did not end the process.")
	}
	if stops.Load() != 1 || !r.Requested() {
		t.Fatalf("The server was stopped %d times.", stops.Load())
	}
	select {
	case <-exits:
		t.Fatal("A second restart ended the process again.")
	case <-time.After(100 * time.Millisecond):
	}
}
