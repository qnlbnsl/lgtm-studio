package link

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Callers that wait behind a slow reading share the next one. None of them uses a reading that
// began before it asked, because a secret can be written in between.
func TestOutgoingFilterSharesAReading(t *testing.T) {
	var reads atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	filter := NewCheckedOutgoingFilter(func() ([]string, error) {
		if reads.Add(1) == 1 {
			close(started)
			<-release
			return []string{"first-secret"}, nil
		}
		return []string{"later-secret"}, nil
	})
	var callers sync.WaitGroup
	callers.Go(func() { _ = filter.Refresh() })
	<-started
	for range 20 {
		callers.Go(func() {
			if masked := filter.MaskText("a later-secret here"); masked != "a [redacted] here" {
				t.Errorf("a waiting caller used a reading from before it asked: %q", masked)
			}
		})
	}
	// Let the callers reach the lock. A caller that is late reads the source itself.
	time.Sleep(200 * time.Millisecond)
	close(release)
	callers.Wait()
	shared := reads.Load()
	if shared >= 11 {
		t.Errorf("20 waiting callers read the source %d times", shared-1)
	}
	_ = filter.Refresh()
	if reads.Load() != shared+1 {
		t.Error("a caller that came later did not read the source again")
	}
}
