package testrun

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/statetest"
)

func TestCIIsolationRunnerSockets(t *testing.T) {
	t.Parallel()
	if os.Getenv("TEST_CLIENT_SOCKETS") == "1" {
		checkRunnerSockets(t)
		return
	}

	stateDir := filepath.Join(t.TempDir(), strings.Repeat("a", 80))
	folders, err := newPartFolders(filepath.Join(stateDir, "tests", "parts", newID()))
	if err != nil {
		t.Fatal(err)
	}
	program := testSandboxProgram(t)
	opts := Options{
		SandboxProgram: func(context.Context) (string, error) { return program, nil },
		StateDir:       stateDir, Env: []string{"PATH=/usr/bin:/bin"},
	}
	wrap, err := jobSandbox(t.Context(), opts, folders, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folders.source, "test"), binary, 0o700); err != nil {
		t.Fatal(err)
	}
	launch := launcher{wrap: wrap}
	env := partEnvironment(opts.Env, folders, &Suite{Env: map[string]string{"TEST_CLIENT_SOCKETS": "1"}})
	for range 2 {
		result := launch.run(t.Context(), process{
			argv: []string{"./test", "-test.run=^TestCIIsolationRunnerSockets$"},
			dir:  folders.source, env: env, limit: 20 * time.Second,
		})
		if result.failed() {
			t.Fatal(result.output, result.err)
		}
	}
}

// The paired tests put the runner home beneath the runtime folder. Falling
// back to a group-writable cache breaks enrollment, and the full temporary
// path of a part can leave too little room for the agent supervisor's socket.
func checkRunnerSockets(t *testing.T) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if info, err := os.Lstat(base); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("Missing private runtime folder %q: %v", base, err)
	}
	// Leave the home behind. The second invocation must get a fresh folder.
	home := filepath.Join(base, "c1234567890")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	folder, err := statetest.Folder(t, filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	runner := filepath.Join(folder.Paths().Dir, "runner")
	if err := os.Mkdir(runner, 0o700); err != nil {
		t.Fatal(err)
	}
	socket, err := net.Listen("unix", filepath.Join(runner, "tools.sock"))
	if err != nil {
		t.Fatal(err)
	}
	socket.Close()
}
