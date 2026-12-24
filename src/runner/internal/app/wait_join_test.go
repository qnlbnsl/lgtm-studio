package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/statetest"
)

// A runner that waits for its join leaves the state folder's lock to lgtm-runner join, logs one
// line, and starts once the identity is saved and the join has let go of the folder (issue 1661).
func TestWaitForJoinLeavesTheLockToTheJoin(t *testing.T) {
	// Serial. This case changes the shared joinCheckInterval setting.
	previous := joinCheckInterval
	joinCheckInterval = 5 * time.Millisecond
	t.Cleanup(func() { joinCheckInterval = previous })

	opts, log := appOptions(t)
	if err := os.MkdirAll(opts.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 1)
	go func() { done <- WaitForJoin(context.Background(), opts) }()

	quiet := func(reason string) {
		t.Helper()
		select {
		case <-done:
			t.Fatalf("the wait ended %s", reason)
		case <-time.After(20 * joinCheckInterval):
		}
	}
	quiet("without an identity")
	// The join takes the folder while the runner waits.
	join, err := statetest.Folder(t, opts.StateDir)
	if err != nil {
		t.Fatalf("the join could not take the state folder while the runner waited: %v", err)
	}
	if err := os.WriteFile(filepath.Join(opts.StateDir, state.IdentityFile), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	quiet("while the join still held the folder")
	if err := join.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case started := <-done:
		if !started {
			t.Fatal("the wait reported an end instead of a start")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the runner did not start after the join")
	}
	if lines := strings.Count(strings.TrimSpace(log.String()), "\n") + 1; lines != 1 || !strings.Contains(log.String(), "runner_waiting_for_join") {
		t.Errorf("the wait logged %d lines, want one: %q", lines, log.String())
	}
}

func TestWaitForJoinEndsWithItsContext(t *testing.T) {
	// Serial. This case changes the shared joinCheckInterval setting.
	previous := joinCheckInterval
	joinCheckInterval = 5 * time.Millisecond
	t.Cleanup(func() { joinCheckInterval = previous })
	opts, _ := appOptions(t)
	opts.Stderr = new(bytes.Buffer)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- WaitForJoin(ctx, opts) }()
	time.Sleep(10 * joinCheckInterval)
	cancel()
	select {
	case started := <-done:
		if started {
			t.Fatal("a stopped wait reported a start")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end with its context")
	}
}
