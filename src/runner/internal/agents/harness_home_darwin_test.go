package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

func TestNativeProfileHomeInsideSeatbelt(t *testing.T) {
	t.Parallel()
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

func TestPinnedModuleDirectoryInsideSeatbelt(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	pkg := filepath.Join(layout.state, "adapter", cursorHarness, "release")
	modules := filepath.Join(pkg, "prebuilds", "darwin-arm64")
	if err := os.MkdirAll(modules, 0700); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(pkg, "cursor-agent")
	member := filepath.Join(modules, "module.node")
	other := filepath.Join(modules, "unlisted")
	for p, data := range map[string]string{program: "#!/bin/sh\n/bin/ls \"$1\" >/dev/null && /bin/cat \"$2\" >/dev/null && ! /bin/cat \"$3\" 2>/dev/null\n", member: "pinned", other: "private"} {
		if err := os.WriteFile(p, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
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
	launch, err := iso.startLaunch(adapterLaunch{Program: program, Args: []string{modules, member, other}, Harness: cursorHarness, Members: map[string][32]byte{program: {}, member: {}}}, "module-test", folder, "", &linkv1.StartAgent{AgentId: "module-agent", Harness: cursorHarness, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY})
	if err != nil {
		t.Fatal(err)
	}
	cmd, plan, err := sandboxCommand(launch, []string{"PATH=/usr/bin:/bin"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	cmd.Dir = folder
	if err := cmd.Run(); err != nil {
		t.Fatalf("pinned module directory permissions: %v", err)
	}
}
