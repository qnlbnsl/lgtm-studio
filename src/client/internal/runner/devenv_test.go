package runner

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/devenv/devtest"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestAgentCheckoutTools(t *testing.T) {
	// Serial. This case changes the process environment.
	// The tool probes use TMPDIR, while testing.T.TempDir prefers GOTMPDIR.
	// Keep the synthetic installations under the same trusted parent.
	tools := devtest.ToolDir(t)
	t.Setenv("TMPDIR", tools)
	t.Setenv("GOTMPDIR", tools)
	layout := newSandboxTestLayout(t)
	t.Setenv("HOME", layout.home)
	program := testSandboxProgram(t)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}
	versions := filepath.Join(layout.home, ".nvm", "versions", "node")
	for _, version := range []string{"24.14.0", "26.13.0"} {
		write(filepath.Join(versions, "v"+version, "bin", "node"), "#!/bin/sh\necho v"+version+"\n")
	}
	write(filepath.Join(versions, "v24.14.0", "bin", "pnpm"), "#!/bin/sh\nexit 1\n")
	write(filepath.Join(layout.home, ".local", "share", "pnpm", "global", "v11", "entry", "node_modules", "pnpm", "pnpm"), "#!/bin/sh\n[ \"$(node --version)\" = v26.13.0 ] && echo 12.16.1\n")
	first, second := filepath.Join(layout.home, "first"), filepath.Join(layout.home, "second")
	write(filepath.Join(first, ".nvmrc"), "24.14.0")
	write(filepath.Join(second, ".nvmrc"), "26")
	write(filepath.Join(second, "package.json"), `{"engines":{"node":">=26.13 <27"},"packageManager":"pnpm@12.16.1"}`)
	defaultPath := filepath.Join(versions, "v24.14.0", "bin") + ":/usr/bin:/bin"
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, SearchPath: defaultPath, DisableToolInstall: true})
	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: program})
	req := &linkv1.StartAgent{AgentId: "tools", Harness: "claude", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS}
	base := adapterLaunch{Program: "/bin/sh", Args: []string{"-ec", `test ! -w "$(command -v node)"
node --version
if test -f package.json; then pnpm --version; fi`}}
	for i, root := range []string{first, second, first} {
		launch, err := iso.startLaunch(base, []string{"run1", "run2", "run3"}[i], root, "", req)
		if err != nil {
			var diagnostic acpDiagnostic
			if errors.As(err, &diagnostic) {
				t.Fatalf("start %d: %s", i, diagnostic.message)
			}
			t.Fatalf("start %d: %v", i, err)
		}
		// The guard is a separate process. Exercise the actual handoff format.
		raw, err := json.Marshal(launch)
		if err != nil {
			t.Fatal(err)
		}
		var received adapterLaunch
		if err := json.Unmarshal(raw, &received); err != nil {
			t.Fatal(err)
		}
		dir := openClaimTestDirectory(t, root)
		env, ok := guardEnvironment([]string{"HOME=" + layout.home, "PATH=" + defaultPath}, received)
		if !ok {
			t.Fatal("guard rejected launch")
		}
		cmd, plan, err := sandboxCommand(received, env, dir)
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		plan.Close()
		want := "v24.14.0\n"
		if root == second {
			want = "v26.13.0\n12.16.1\n"
		}
		if err != nil || string(out) != want {
			t.Fatalf("start %d: %v, got %q, want %q", i, err, out, want)
		}
	}
	write(filepath.Join(second, ".nvmrc"), "24")
	_, err := iso.startLaunch(base, "conflict", second, "", req)
	var detail acpDiagnostic
	if !errors.As(err, &detail) || !strings.Contains(detail.message, "conflicting") {
		t.Fatalf("missing diagnostic for conflicting pins: %v", err)
	}
}
