package previews

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestPreviewScopeMemoryLimit(t *testing.T) {
	// Only this preview's transient scope has the small test limit.
	r := sandboxedPreviewRunner(t)
	r.memoryLimit = 32 << 20
	for _, name := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if value, ok := os.LookupEnv(name); ok {
			r.opts.Env = append(r.opts.Env, name+"="+value)
		}
	}
	if r.limitPreview(t.Context(), &exec.Cmd{}) == nil {
		t.Skip("The user manager cannot enforce a preview memory limit.")
	}
	got := newReports()
	req := &link.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Port: freePort(t),
		Command: `value=$(/usr/bin/head -c 67108864 /dev/zero | /usr/bin/tr '\000' x)`}
	if r.Run(req, got.emit) != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("The preview did not start.")
	}
	events := got.wait(t, previewOne, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	last := events[len(events)-1]
	if len(events) != 2 || last.FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED || !strings.Contains(last.Error, "memory limit") {
		t.Fatalf("The scope ended during startup with %v.", events)
	}
}
