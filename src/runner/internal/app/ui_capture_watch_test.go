package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/serve"
)

// The runner starts on a busy machine, and its first checks run out of time. It must not say that the
// installation is broken, and it must find out by itself later.
func TestCaptureCheckRunsAgainAfterASlowStart(t *testing.T) {
	t.Parallel()
	missing := errors.New("Chromium is missing.")
	for name, tc := range map[string]struct {
		answers []error
		want    []string
	}{
		"slow, slow, then ready":     {[]error{serve.ErrUIBusy, serve.ErrUIBusy, nil}, []string{"ui_capture_unchecked", "ui_capture_unchecked", "ui_capture_available"}},
		"slow, then without browser": {[]error{serve.ErrUIBusy, missing}, []string{"ui_capture_unchecked", "ui_capture_unavailable"}},
		"without browser":            {[]error{missing}, []string{"ui_capture_unavailable"}},
		"ready":                      {[]error{nil}, []string{"ui_capture_available"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var log bytes.Buffer
			checks := 0
			watchUICapture(t.Context(), slog.New(slog.NewTextHandler(&log, nil)), func(context.Context) error {
				checks++
				return tc.answers[checks-1]
			}, time.Millisecond)
			lines := strings.Split(strings.TrimSpace(log.String()), "\n")
			if checks != len(tc.answers) || len(lines) != len(tc.want) {
				t.Fatalf("The runner checked %d times and wrote:\n%s", checks, log.String())
			}
			for i, want := range tc.want {
				if !strings.Contains(lines[i], "msg="+want) {
					t.Errorf("Line %d is %q, want %s.", i+1, lines[i], want)
				}
			}
			if strings.Contains(log.String(), missing.Error()) != (tc.answers[checks-1] == missing) {
				t.Errorf("The log names the wrong reason:\n%s", log.String())
			}
		})
	}
}

func TestCaptureCheckEndsWithTheRunner(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchUICapture(ctx, slog.New(slog.DiscardHandler), func(context.Context) error { return serve.ErrUIBusy }, time.Hour)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("The check outlived the runner.")
	}
}
