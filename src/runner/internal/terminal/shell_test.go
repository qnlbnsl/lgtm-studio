package terminal

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

// TestMain runs the terminal keeper or the foreground interrupt probe when the test starts them.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == KeeperRole {
		os.Exit(KeeperMain())
	}
	if len(os.Args) == 2 && os.Args[1] == "--terminal-interrupt-probe" {
		interrupt := make(chan os.Signal, 1)
		signal.Notify(interrupt, os.Interrupt)
		_, _ = os.Stdout.WriteString("interrupt-ready\n")
		<-interrupt
		os.Exit(130)
	}
	os.Exit(m.Run())
}

// newTestManager returns a manager whose keepers are this test program. The shell is /bin/sh with
// a home folder of its own, so that no profile of the machine runs.
func newTestManager(t *testing.T, state string) *Manager {
	t.Helper()
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return NewManager(Options{
		StateDir: state, Helper: helper, RunnerWait: time.Minute,
		Env: []string{
			"SHELL=/bin/sh", "HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"),
			"LGTM_RUNNER_SECRET=hidden", "TERM=dumb", "PS1=$ ", "TERMINAL_TEST_HELPER=" + helper,
		},
	})
}

// openTestShell registers cleanup after the home, state and working folders.
// Close acknowledges a request before the shell has finished writing history.
// Remember both process IDs now, since explicit exits can remove the record.
func openTestShell(t *testing.T, manager *Manager, id, folder string) *Attachment {
	t.Helper()
	a, err := manager.Open(t.Context(), id, folder, 80, 24)
	rec, findErr := manager.find(id)
	if findErr != nil {
		t.Fatalf("open %s: %v", id, errors.Join(err, findErr))
	}
	var group int
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testtime.Wait(t, 10*time.Second))
		defer cancel()
		_ = manager.Close(ctx, id)
		for alive(rec.PID) || (group > 1 && alive(-group)) {
			select {
			case <-ctx.Done():
				t.Errorf("terminal %s still has keeper %d or shell group %d", id, rec.PID, group)
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	group = shellGroup(t, rec.PID)
	if err != nil {
		t.Fatalf("open %s: %v", id, err)
	}
	return a
}

// reader collects the events of an attachment.
type reader struct {
	events chan Event
	errs   chan error
	seen   strings.Builder
}

func read(a *Attachment) *reader {
	r := &reader{events: make(chan Event, 1024), errs: make(chan error, 1)}
	go func() {
		for {
			event, err := a.Receive()
			if err != nil {
				r.errs <- err
				return
			}
			r.events <- event
			if event.Exited {
				return
			}
		}
	}()
	return r
}

// until waits for output that contains want and returns everything seen so far.
func (r *reader) until(t *testing.T, want string) string {
	t.Helper()
	deadline := time.After(testtime.Wait(t, 10*time.Second))
	for !strings.Contains(r.seen.String(), want) {
		select {
		case event := <-r.events:
			r.seen.Write(event.Data)
		case err := <-r.errs:
			t.Fatalf("the attachment ended with %v before %q; output %q", err, want, r.seen.String())
		case <-deadline:
			t.Fatalf("no %q in the output %q", want, r.seen.String())
		}
	}
	return r.seen.String()
}

// exit waits for the end of the shell and returns its exit code.
func (r *reader) exit(t *testing.T) int32 {
	t.Helper()
	deadline := time.After(testtime.Wait(t, 10*time.Second))
	for {
		select {
		case event := <-r.events:
			if event.Exited {
				return event.ExitCode
			}
			r.seen.Write(event.Data)
		case err := <-r.errs:
			t.Fatalf("the attachment ended with %v before the shell's end", err)
		case <-deadline:
			t.Fatal("the shell did not end")
		}
	}
}

// TestShellRunsInAPseudoTerminal checks the rules of a shell: the SHELL of the runner as a login
// shell in the folder of its place, the environment without LGTM_ variables and with TERM and
// COLORTERM, sizes from 10 to 500 columns and 5 to 300 rows, Control and C, and the exit code at
// the end.
func TestShellRunsInAPseudoTerminal(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, t.TempDir())
	folder := t.TempDir()

	if _, err := manager.Open(context.Background(), "t-1", folder, 9, 24); !errors.Is(err, ErrSize) {
		t.Fatalf("an open with 9 columns returned %v, want ErrSize", err)
	}
	attachment := openTestShell(t, manager, "t-1", folder)
	defer attachment.Close()
	if attachment.Oldest != 0 {
		t.Fatalf("a new terminal starts at %d", attachment.Oldest)
	}
	out := read(attachment)
	if err := attachment.Write([]byte(`printf 'T=%s C=%s L=%s Z=%s\n' "$TERM" "$COLORTERM" "${LGTM_RUNNER_SECRET-none}" "$0"; stty size; pwd` + "\n")); err != nil {
		t.Fatal(err)
	}
	seen := out.until(t, "T=xterm-256color C=truecolor L=none Z=-sh")
	resolved, _ := filepath.EvalSymlinks(folder)
	seen = out.until(t, resolved)
	if !strings.Contains(seen, "24 80") {
		t.Fatalf("stty size did not print 24 80: %q", seen)
	}
	if err := manager.Resize(context.Background(), "t-1", 100, 30); err != nil {
		t.Fatal(err)
	}
	if err := manager.Resize(context.Background(), "t-1", 501, 30); !errors.Is(err, ErrSize) {
		t.Fatalf("a resize to 501 columns returned %v, want ErrSize", err)
	}
	write := func(input string) {
		t.Helper()
		if err := attachment.Write([]byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	write("stty size\n")
	out.until(t, "30 100")
	// The foreground process announces readiness only after it can receive the interrupt.
	write(`"$TERMINAL_TEST_HELPER" --terminal-interrupt-probe; printf 'interrupt-status=%s\n' "$?"` + "\n")
	out.until(t, "interrupt-ready")
	limit := testtime.Wait(t, 5*time.Second)
	started := time.Now()
	write("\x03")
	out.until(t, "interrupt-status=130")
	if time.Since(started) > limit {
		t.Fatal("Control and C did not stop the command")
	}
	write("echo after-$((40+2))\n")
	out.until(t, "after-42")
	write("exit 3\n")
	if code := out.exit(t); code != 3 {
		t.Fatalf("the exit code is %d, want 3", code)
	}
	waitGone(t, manager, "t-1")
}

// waitGone waits until the machine no longer holds a terminal.
func waitGone(t *testing.T, manager *Manager, id string) {
	t.Helper()
	deadline := time.Now().Add(testtime.Wait(t, 10*time.Second))
	for {
		_, err := manager.find(id)
		if errors.Is(err, ErrNotFound) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the machine still holds %s: %v", id, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestEightTerminalsAtMost checks the rule "A machine runs at most 8 terminals."
func TestEightTerminalsAtMost(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t, t.TempDir())
	folder := t.TempDir()
	ids := []string{"a-1", "a-2", "a-3", "a-4", "a-5", "a-6", "a-7", "a-8", "a-9"}

	for _, id := range ids[:8] {
		attachment := openTestShell(t, manager, id, folder)
		_ = attachment.Close()
	}
	if _, err := manager.Open(context.Background(), "a-9", folder, 80, 24); !errors.Is(err, ErrLimit) {
		t.Fatalf("a ninth terminal returned %v, want ErrLimit", err)
	}
	if err := manager.Close(context.Background(), "a-3"); err != nil {
		t.Fatal(err)
	}
	waitGone(t, manager, "a-3")
	attachment := openTestShell(t, manager, "a-9", folder)
	_ = attachment.Close()
}

// TestKeeperHoldsTheShellAcrossARestart checks the rule "A restart of the runner keeps its
// terminals": a second manager on the same state folder, as a restarted runner, attaches the same
// shell with its kept output. A newer attachment ends the older one, and nothing of the terminal's
// bytes is written into the state folder.
func TestKeeperHoldsTheShellAcrossARestart(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	first := newTestManager(t, state)

	attachment := openTestShell(t, first, "r-1", t.TempDir())
	out := read(attachment)
	_ = attachment.Write([]byte("cd / && echo first-$((2+3))\n"))
	out.until(t, "first-5")
	_ = attachment.Close()

	restarted := newTestManager(t, state)
	if held := restarted.Recover(); held != 1 {
		t.Fatalf("the restarted runner holds %d terminals, want 1", held)
	}
	again, err := restarted.Attach(context.Background(), "r-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if again.Oldest != 0 || again.Next == 0 {
		t.Fatalf("the attachment starts at %d with next %d", again.Oldest, again.Next)
	}
	replay := read(again)
	replay.until(t, "first-5")
	_ = again.Write([]byte("echo second-$((3+4)) in $(pwd)\n"))
	replay.until(t, "second-7 in /")

	// A newer attachment takes the terminal from the older one.
	newest, err := restarted.Attach(context.Background(), "r-1", again.Next)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-replay.errs:
		if !errors.Is(err, ErrTaken) {
			t.Fatalf("the older attachment ended with %v, want ErrTaken", err)
		}
	case <-time.After(testtime.Wait(t, 5*time.Second)):
		t.Fatal("the older attachment was not ended")
	}
	latest := read(newest)
	_ = filepath.WalkDir(state, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), "first-") || strings.Contains(string(data), "second-") {
			t.Errorf("%s holds bytes of the terminal", path)
		}
		return nil
	})
	if err := restarted.Close(context.Background(), "r-1"); err != nil {
		t.Fatal(err)
	}
	latest.exit(t)
	waitGone(t, restarted, "r-1")
}
