package terminals

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

func TestOwnerContextIsBoundToTheLiveCallAndReplayed(t *testing.T) {
	t.Parallel()
	call := &machinecalls.Long{}
	old := &machinecalls.Long{}
	terminal := &live{call: call, synced: true, wake: make(chan struct{})}
	page := &attachment{id: "first", t: terminal}

	admit := func(call *machinecalls.Long, sequence uint64, directory, command string) {
		terminal.admitContext(call, &linkv1.TerminalContextReport{
			Sequence: sequence, Directory: directory, Command: command,
			GitRef: &linkv1.TerminalContextReport_Branch{Branch: "feature/context"},
		})
	}
	admit(call, 3, "/test/checkout", "sleep")
	admit(old, 4, "/test/retired", "echo")
	admit(call, 2, "/test/stale", "echo")
	admit(call, 4, "relative", "echo")
	admit(call, 4, "/test/checkout", "curl secret")
	admit(call, 4, "/test/checkout", "sleep\x1b")
	admit(call, 4, "/test/"+strings.Repeat("x", 1024), "sleep")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	next := func(page *attachment) *lgtmv1.AttachTerminalResponse {
		t.Helper()
		ready, stop := context.WithCancel(ctx)
		stop()
		frame, err := page.next(ready)
		if err != nil {
			t.Fatalf("the page did not have a ready snapshot: %v", err)
		}
		return frame
	}
	first := next(page).GetAttached().GetOwnerShellContext()
	if first.GetDirectory() != "/test/checkout" || first.GetBranch() != "feature/context" || first.GetCommand() != "sleep" {
		t.Fatalf("attached context = %v", first)
	}
	admit(call, 4, "/test/checkout", "")
	if cleared := next(page).GetOwnerShellContext(); cleared == nil || cleared.GetCommand() != "" || cleared.GetBranch() != "feature/context" {
		t.Fatalf("prompt context = %v", cleared)
	}
	page2 := &attachment{id: "second", t: terminal}
	if replay := next(page2).GetAttached().GetOwnerShellContext(); replay == nil || replay.GetCommand() != "" || replay.GetDirectory() != "/test/checkout" {
		t.Fatalf("reattached context = %v", replay)
	}
}
