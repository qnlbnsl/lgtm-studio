package realserver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// architectureSpec opens the Architecture page in the desktop installation (row "Modes" of
// docs/architecture-floorplan-parity.md). Its stack differs from the others in two ways. The server
// runs in the local profile, which the packaged desktop starts: SQLite in a temporary folder, keys
// of the user, and the local enrollment of its own client. The repository is a copy of the fixture
// application of the runner's scanner, so that the scan finds a website, a server and a worker.
//
// The browser is a Chromium of Playwright, not the window of the packaged desktop. The dedicated
// agent is the stand-in of src/server/integration/link/, which calls the Architecture tools that the spec scripts.
// It is a global chat, so the runner starts it inside bubblewrap, as on a real desktop. No model and
// no real harness take part.
const architectureSpec = "architecture-personal.spec.ts"

// bubblewrap finds a bubblewrap that can confine on this machine, as the paired checks of
// isolation do (src/server/integration/link/isolation_fixture_test.go): LGTM_TEST_BUBBLEWRAP, or else the
// system's copy. The spec needs one, so it fails without it.
func bubblewrap(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{os.Getenv("LGTM_TEST_BUBBLEWRAP"), "/usr/bin/bwrap"} {
		if candidate == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		err := exec.CommandContext(ctx, candidate, "--die-with-parent", "--unshare-pid", "--ro-bind", "/", "/",
			"--proc", "/proc", "--dev", "/dev", "--", "/bin/true").Run()
		cancel()
		if err == nil {
			return candidate
		}
	}
	t.Fatal("No bubblewrap can confine on this machine. Set LGTM_TEST_BUBBLEWRAP to one that can.")
	return ""
}

// scriptBeforeSend writes the stand-in's configuration of a start before its command leaves the
// server, as the paired checks of global chats do (src/server/integration/link/sign_ins_fixture_test.go). The
// identifier of a start is the identifier of its command. A command that starts nothing leaves an
// unused script behind.
func (s *stack) scriptBeforeSend(_ context.Context, _, command string) error {
	if s.scripts == "" || command == "" || strings.ContainsAny(command, `/\`) || command == "describe" {
		return nil
	}
	path := filepath.Join(s.scripts, command+".json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return writeJSON(path, s.config(command))
}

// showAgents writes the server's list of agents into the test's output, with the state and the
// last error of each, because the logs of the stack do not say why an agent ended.
func (s *stack) showAgents(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
	defer cancel()
	watch, err := s.agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil {
		t.Logf("Could not read the agents: %v.", err)
		return
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Logf("The agents watch gave no first message: %v.", watch.Err())
		return
	}
	s.mu.Lock()
	t.Logf("Starts that reached the stand-in: %v.", s.starts)
	s.mu.Unlock()
	for _, agent := range watch.Msg().GetAll().GetAgents() {
		encoded, _ := protojson.Marshal(agent)
		t.Logf("Agent: %s", encoded)
	}
}

// copySample copies the fixture application of src/runner/internal/architecture/testdata/shop into
// a new checkout. addRepository makes it a Git repository with one commit.
func copySample(t *testing.T, checkout string) {
	t.Helper()
	source, err := filepath.Abs(filepath.Join("..", "..", "..", "src", "runner", "internal", "architecture", "testdata", "shop"))
	if err != nil {
		t.Fatal("Could not find the fixture application.")
	}
	if err := os.CopyFS(checkout, os.DirFS(source)); err != nil {
		t.Fatalf("Could not copy the fixture application: %v.", err)
	}
}
