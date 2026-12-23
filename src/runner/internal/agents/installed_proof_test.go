//go:build linux

package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// This additional local check uses real tools from an opted-in machine.
// The regular sandbox tests use deterministic installations in a temporary home.
func TestInstalledCheckoutTools(t *testing.T) {
	// Serial. This test resolves installed tool versions from the user's home directory.
	if os.Getenv("LGTM_TEST_INSTALLED_TOOLS") != "1" {
		t.Skip("set LGTM_TEST_INSTALLED_TOOLS=1 with both Node versions and the Studio toolchain installed")
	}

	home := os.Getenv("HOME")
	program, ok := sandbox.Choose("")
	if !ok {
		t.Fatal("no sandbox")
	}
	path := os.Getenv("PATH")
	defaultNode := func() string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "node", "--version").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	before := defaultNode()
	state := t.TempDir()
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: state, Home: home, SearchPath: path, DisableToolInstall: true})
	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: program})
	req := &linkv1.StartAgent{AgentId: "tools", Harness: "claude", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS}
	first, second := t.TempDir(), t.TempDir()
	write := func(root, name, data string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(first, ".nvmrc", "24")
	write(second, ".nvmrc", "26.13.0")
	write(second, "package.json", `{"engines":{"node":">=26.13 <27"},"packageManager":"pnpm@12.16.1"}`)
	write(second, "go.mod", "module example\ngo 1.26.0\ntoolchain go1.26.11\n")
	for i, root := range []string{first, second, first} {
		check := `set -eu
node --version
if [ -f package.json ]; then
pnpm --version
go version
test -f "$(go env GOROOT)/src/runtime/runtime.go"
fi`
		base := adapterLaunch{Program: "/bin/sh", Args: []string{"-c", check}}
		launch, err := iso.startLaunch(base, []string{"first", "second", "again"}[i], root, "", req)
		if err != nil {
			t.Fatalf("%#v", err)
		}
		dir := openClaimTestDirectory(t, root)
		env, ok := guardEnvironment([]string{"HOME=" + home, "PATH=" + path}, launch)
		if !ok {
			t.Fatal("rejected guard environment")
		}
		cmd, plan, err := sandboxCommand(launch, env, dir)
		if err != nil {
			t.Fatal(err)
		}
		want := "v24."
		if root == second {
			want = "v26.13.0\n12.16.1\ngo version go1.26.11 "
		}
		out, err := cmd.CombinedOutput()
		plan.Close()
		t.Logf("agent %d %s", i, out)
		if err != nil || !strings.HasPrefix(string(out), want) {
			t.Fatalf("agent %v", err)
		}
		jobEnv := launch.Sandbox.Development.Apply([]string{"PATH=" + path, "HOME=" + root})
		args, outer := sandbox.JobCommand(root, []string{"/bin/sh", "-c", check}, jobEnv)
		command, err := sandbox.WrapJob(program, state, []string{root}, launch.Sandbox.Development.ReadOnly, "", true, args)
		if err != nil {
			t.Fatal(err)
		}
		job := exec.CommandContext(t.Context(), command.Path, command.Args[1:]...)
		job.Env = outer
		out, err = job.CombinedOutput()
		t.Logf("test job %d %s", i, out)
		if err != nil || !strings.HasPrefix(string(out), want) {
			t.Fatalf("job %v", err)
		}
	}
	after := defaultNode()
	t.Logf("default before %q after %q", before, after)
	if before != after || path != os.Getenv("PATH") {
		t.Fatal("default changed")
	}
}
