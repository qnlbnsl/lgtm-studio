package actions

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWindowsRefusesActionsBeforeCheckout(t *testing.T) {
	t.Parallel()
	r, err := New(Options{StateDir: t.TempDir(), Check: func(context.Context, string) (string, error) {
		t.Fatal("native Windows attempted to inspect the checkout")
		return "", nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
	reports := newRecorder()
	request := &linkv1.RunAction{RunId: testRunID, File: ".github/workflows/test.yml", Commit: strings.Repeat("a", 40)}
	if r.Run(request, reports.emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED || reports.wait(t, time.Second).GetReason() != reasonIsolation {
		t.Fatal("native client did not report unavailable isolation")
	}
}
