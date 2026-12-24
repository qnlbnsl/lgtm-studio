package agents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"
)

func TestGuardLaunchWithEntireToolsetCatalog(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("The runner builds launch plans inside the Linux worker on Windows.")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(root, "sandbox")
	home := filepath.Join(root, "home")
	state := filepath.Join(home, ".local", "state", "lgtm-runner")
	checkout := filepath.Join(home, "repo")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	launch := adapterLaunch{
		Program: "/bin/sh",
		Members: map[string][32]byte{program: {}},
		Sandbox: &sandboxLaunch{Program: program, StateFolder: state, Home: home, AgentFolder: checkout, StartID: "all-tools",
			Development: devenv.Selection{Versions: map[string]string{}}},
	}
	for _, name := range toolsets.Names() {
		version := filepath.Join(state, "tools", name, "1.2.3")
		if err := os.MkdirAll(filepath.Join(version, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		sel := &launch.Sandbox.Development
		sel.Versions[name] = "1.2.3"
		sel.ReadOnly = append(sel.ReadOnly, version)
		sel.Bins = append(sel.Bins, filepath.Join(version, "bin"))
	}
	data, err := json.Marshal(launch)
	if err != nil {
		t.Fatal(err)
	}
	var received adapterLaunch
	if err := json.Unmarshal(data, &received); err != nil {
		t.Fatal(err)
	}
	if !validSandboxLaunch(received) {
		t.Fatalf("guard rejected the launch with %d tool directories", len(launch.Sandbox.Development.Bins))
	}
	env, ok := guardEnvironment([]string{"PATH=/usr/bin"}, received)
	if !ok {
		t.Fatal("guard rejected the launch environment")
	}
	command, plan, err := sandboxCommand(received, env, openClaimTestDirectory(t, checkout))
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if want := strings.Join(launch.Sandbox.Development.Bins, string(filepath.ListSeparator)); !strings.Contains(strings.Join(command.Env, "\n"), want) {
		t.Fatalf("guard omitted the selected tool directories: %q", command.Env)
	}
	for _, folder := range launch.Sandbox.Development.ReadOnly {
		if !slices.ContainsFunc(plan.Rows, func(row sandbox.Row) bool {
			return row.Target == folder && row.Kind == sandbox.RowBindFD && !row.Writable
		}) {
			t.Errorf("launch plan has no read-only mount for %s", filepath.Base(filepath.Dir(folder)))
		}
	}
}

func TestToolsWaitOutsideGuardStartupBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		setup, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		time.Sleep(time.Second)
		resumed, finish, err := prepareOutsideStartupBudget(ctx, setup, stop, func(install context.Context) error {
			time.Sleep(3 * time.Second)
			return install.Err()
		})
		defer finish()
		if err != nil {
			t.Fatalf("guard startup interrupted development preparation: %v", err)
		}
		if deadline, _ := resumed.Deadline(); time.Until(deadline) != time.Second {
			t.Fatalf("remaining guard startup budget = %s, want 1s", time.Until(deadline))
		}
		cancel()
		if err := resumed.Err(); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation did not reach the resumed guard: %v", err)
		}
	})
}
