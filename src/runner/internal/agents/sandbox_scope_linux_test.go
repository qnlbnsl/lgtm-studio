package agents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

func TestGuardRecordsScopeMemoryLimit(t *testing.T) {
	// Serial. This test triggers a memory kill through the systemd user manager.
	layout := newSandboxTestLayout(t)
	requireIsolationTestGuardState(t, layout.state)
	limiter := sandbox.NewLimiter()
	if !limiter.Available(t.Context()) {
		t.Skip("no systemd user manager")
	}
	limiter.Slice = "lgtmguardtest" + rand.Text() + ".slice"
	// Both subprocesses run in the test scope. The scope caps the allocation at 32 mebibytes.
	program := isolationTestScript(t, layout.root, "bwrap", `
value=$(/usr/bin/head -c 67108864 /dev/zero | /usr/bin/tr '\000' x)
test -n "$value"
`)
	body, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(layout.home, "work")
	if err := os.Mkdir(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	prefix := limiter.Wrap(sandbox.Command{}).Args
	// Without MemorySwapMax=0 a host with swap moves the allocation out instead of ending it, as the
	// runner's own slice prevents (sandbox.Limiter.Start).
	scope := &sandbox.Scope{Prefix: slices.Insert(prefix, 1, "--property=MemoryMax=32M", "--property=MemorySwapMax=0"), Systemctl: limiter.ControlProgram()}
	for _, name := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if value, ok := os.LookupEnv(name); ok {
			scope.Variables = append(scope.Variables, name+"="+value)
		}
	}
	build := buildACPFixture(t)
	launch := adapterLaunch{
		Program: build.agent,
		Members: map[string][32]byte{
			build.agent: build.digest,
			program:     sha256.Sum256(body),
		},
		Sandbox: &sandboxLaunch{Program: program, StateFolder: layout.state, Home: layout.home,
			StartID: "memory-scope", AgentFolder: checkout, Scope: scope},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	journal := filepath.Join(layout.state, "runner", "memory-scope.json")
	process, err := startGuard(ctx, guardSpec{Helper: build.helper, Launch: launch, Directory: dir, JournalPath: journal})
	if err != nil {
		t.Fatal(err)
	}
	defer process.Stop()
	defer process.Output.Close()
	_ = process.Input.Close()
	if err := process.GroupGone(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, process.Output); err != nil {
		t.Fatal(err)
	}
	record, err := readGuardJournal(journal)
	if err != nil || !record.GroupGone || !record.MemoryLimit {
		t.Fatalf("the guard proved gone=%v at the memory limit=%v: %v", record.GroupGone, record.MemoryLimit, err)
	}
}
