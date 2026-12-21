package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// countReconnects runs an enrolled client against a peer that refuses every stream before Welcome, for the
// window, and returns the number of connection attempts the peer saw.
func countReconnects(t *testing.T, delays []time.Duration, window time.Duration) int64 {
	t.Helper()
	var attempts atomic.Int64
	p := newAppPeer(t, nil, func(*appPeer, *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]) error {
		attempts.Add(1)
		return connect.NewError(connect.CodeUnavailable, errors.New("the fixture refuses every stream"))
	})
	opts, _ := appOptions(t)
	seedApp(t, opts, p, false)
	opts.ReconnectDelays = delays
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() { done <- Run(ctx, opts) }()
	select {
	case <-time.After(window):
	case <-done:
		cancel()
		t.Fatal("the client stopped while the server refused its streams")
	}
	seen := attempts.Load()
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the client did not stop after cancellation")
	}
	return seen
}

// TestAppReconnectDelays proves that Options.ReconnectDelays replaces the waits between failed connection
// attempts, and that nil keeps the production delays of 1, 2, 4, 8 and 15 seconds.
func TestAppReconnectDelays(t *testing.T) {
	// Serial. A concurrent fork can retain the folder lock between enrollment and the reconnect loop.
	t.Run("short delays are used", func(t *testing.T) {
		t.Parallel()
		// With a delay of 50 milliseconds, two seconds hold about forty attempts. The production delays allow two.
		if seen := countReconnects(t, []time.Duration{50 * time.Millisecond}, 2*time.Second); seen < 8 {
			t.Fatalf("the client made %d connection attempts in two seconds with a delay of 50 milliseconds, want at least 8", seen)
		}
	})
	t.Run("nil keeps the production delays", func(t *testing.T) {
		t.Parallel()
		// The production attempts start at 0, 1 and 3 seconds, so a window of 2.2 seconds sees exactly two.
		if seen := countReconnects(t, nil, 2200*time.Millisecond); seen != 2 {
			t.Fatalf("the client made %d connection attempts in 2.2 seconds with the production delays, want 2", seen)
		}
	})
}
