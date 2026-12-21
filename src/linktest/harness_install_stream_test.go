package linktest

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Rule 52. The website sees progress while the real machine is still installing. The
// completed snapshot keeps the progress and can be read by a new watch.
func TestHarnessInstallStream(t *testing.T) {
	// Serial. This case changes the process environment.
	f, tap, install := settingsInstallMachine(t, "codex")
	id := installMissingHarness(t, f, tap, install, "codex")
	page := harnessSettingsPage(f)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	request := func() *connect.Request[webv1.FollowHarnessInstallRequest] {
		return connect.NewRequest(&webv1.FollowHarnessInstallRequest{InstallId: id})
	}
	stream, err := page.FollowHarnessInstall(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	released, completed := false, false
	for stream.Receive() {
		frame := stream.Msg()
		switch frame.GetState() {
		case webv1.HarnessInstallState_HARNESS_INSTALL_STATE_RUNNING:
			if !released && strings.Contains(string(frame.GetOutput()), "Installing the pinned parts.") {
				if err := writeLifecycleFile(install.Release, nil); err != nil {
					t.Fatal(err)
				}
				released = true
			}
		case webv1.HarnessInstallState_HARNESS_INSTALL_STATE_INSTALLED:
			if !released || !strings.HasSuffix(string(frame.GetOutput()), "Installed.\n") {
				t.Fatalf("The terminal snapshot did not keep the observed progress and final output: %v.", frame)
			}
			completed = true
		default:
			t.Fatalf("Unexpected installation state: %v.", frame.GetState())
		}
	}
	if stream.Err() != nil || !completed {
		t.Fatalf("Installation stream ended before reporting completion: %v.", stream.Err())
	}
	reopened, err := page.FollowHarnessInstall(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !reopened.Receive() || reopened.Msg().GetState() != webv1.HarnessInstallState_HARNESS_INSTALL_STATE_INSTALLED ||
		!strings.Contains(string(reopened.Msg().GetOutput()), "Installing the pinned parts.") {
		t.Fatalf("The reopened stream did not start at the completed installation: %v.", reopened.Err())
	}
	if reopened.Receive() || reopened.Err() != nil {
		t.Fatalf("The reopened stream did not close after its terminal snapshot: %v.", reopened.Err())
	}
}
