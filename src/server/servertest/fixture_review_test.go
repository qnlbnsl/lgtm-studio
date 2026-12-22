package servertest_test

import (
	"net/http"
	"sync"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const fixturePassword = "fixture restart password"

// Issue 1666: a restart from a subtest keeps serving after the subtest ends.
func TestRestartFromSubtestOutlivesIt(t *testing.T) {
	t.Parallel()
	s := servertest.Start(t, servertest.Options{Password: fixturePassword})
	t.Run("restart", func(t *testing.T) {
		// Serial. The cases share a running server and its state.
		s.Restart(t)
	})
	res, err := s.HTTPClient.Get(s.URL + "/healthz")
	if err != nil {
		t.Fatalf("The restarted server did not answer after its subtest ended: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Errorf("Health returned HTTP %d, want 204.", res.StatusCode)
	}
}

// Issue 1666: two goroutines may stop one fixture at the same time.
func TestConcurrentStopsShareTheFixture(t *testing.T) {
	t.Parallel()
	s := servertest.Start(t, servertest.Options{Password: fixturePassword})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { s.Stop(t) })
	}
	wg.Wait()
}
