package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestNativeProfileHomeInsideSeatbelt(t *testing.T) {
	layout := newSandboxTestLayout(t)
	folder := filepath.Join(layout.home, "checkout")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home})
	iso.record(sandbox.Result{State: sandbox.StateWorks, Program: "/usr/bin/sandbox-exec"})
	home, err := agentHarnessHome(layout.state, "test-account")
	if err != nil {
		t.Fatal(err)
	}
	launch, err := iso.startLaunch(adapterLaunch{Program: "/usr/bin/printenv", Args: []string{"HOME"}, Harness: cursorHarness, SignIn: &harnessSignIn{Home: home}}, "start-test", folder, "", &linkv1.StartAgent{AgentId: "test-account", Harness: cursorHarness, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY})
	if err != nil {
		t.Fatal(err)
	}
	cmd, plan, err := sandboxCommand(launch, cursorEnvironment(launch), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	cmd.Dir = folder
	result, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(result)) != home {
		t.Fatal("native profile received the wrong home inside Seatbelt")
	}
}
