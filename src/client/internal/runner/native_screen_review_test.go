package runner

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestNativeScreenEndReleasesWorkingWithoutAStopHook(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"owner turn", "owner Escape during keeper turn", "unconfirmed cancel"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := nativeSession{screenState: nativeScreenState{hook: nativeWorking}}
			var escape uint64
			var want *nativeTurn
			if name == "owner Escape during keeper turn" {
				want = &nativeTurn{typing: true, submitted: true}
				s.turn = want
				s.screenState.typed = nativeEditorPrompt{turn: want, revision: 5}
				escape = 6
			}
			if name == "unconfirmed cancel" {
				s.screenState.sawWork = true
			}
			if name != "unconfirmed cancel" {
				s.trackNativeScreenLocked(drawnEmpty(screen.Working), true, 0)
			}
			s.trackNativeScreenLocked(drawnEmpty(screen.Unknown), true, escape)
			if got, _ := s.trackNativeScreenLocked(drawnEmpty(screen.Idle), true, escape); got != want || s.screenState.hook != nativeIdle || s.turn != nil {
				t.Fatalf("end = %p, want %p, hook = %s, open turn = %p", got, want, s.screenState.hook, s.turn)
			}
		})
	}
	turn := &nativeTurn{typing: true, submitted: true}
	s := nativeSession{turn: turn, screenState: nativeScreenState{hook: nativeWorking, typed: nativeEditorPrompt{turn: turn}}}
	if got, _ := s.trackNativeScreenLocked(drawnEmpty(screen.Idle), true, 0); got != nil || s.screenState.hook != nativeWorking {
		t.Fatal("an old idle screen ended the working state")
	}
	s.trackNativeScreenLocked(drawnEmpty(screen.Working), true, 0)
	if got, _ := s.trackNativeScreenLocked(drawnEmpty(screen.Idle), true, 0); got != nil || s.turn != turn {
		t.Fatal("a normal redraw preempted the Stop hook's outcome")
	}
}

// drawnEmpty is a reading of the screen with an empty editor.
func drawnEmpty(state screen.State) screen.Observation {
	return screen.Observation{State: state, Input: screen.Empty}
}

// TestNativeScreenCountsOnlySettledReadings checks the two readings of issue 1913: the pinned program
// draws an idle and empty editor for 10 to 40 milliseconds when a permission dialog closes inside a
// turn, and its footer loses "esc to interrupt" while the owner has a draft during a turn. Neither
// ends a turn or confirms a cancel. A settled idle editor does, and an occupied one after an Escape.
func TestNativeScreenCountsOnlySettledReadings(t *testing.T) {
	t.Parallel()
	s := nativeSession{screenState: nativeScreenState{hook: nativeWorking}}
	s.trackNativeScreenLocked(screen.Observation{State: screen.Waiting}, true, 0)
	s.trackNativeScreenLocked(drawnEmpty(screen.Idle), false, 0)
	if s.screenState.hook != nativeWorking || !s.screenState.sawWork {
		t.Fatal("an idle editor that was read once ended the turn")
	}
	draft := screen.Observation{State: screen.Idle, Input: screen.Occupied}
	s.trackNativeScreenLocked(draft, true, 0)
	if s.screenState.hook != nativeWorking {
		t.Fatal("an occupied editor during a turn, with no Escape, ended the turn")
	}
	s.trackNativeScreenLocked(draft, true, 1)
	if s.screenState.hook != nativeIdle {
		t.Fatal("the owner's Escape with a draft did not end the turn")
	}
	s = nativeSession{screenState: nativeScreenState{hook: nativeWorking}}
	s.trackNativeScreenLocked(drawnEmpty(screen.Working), true, 0)
	s.trackNativeScreenLocked(drawnEmpty(screen.Idle), true, 0)
	if s.screenState.hook != nativeIdle {
		t.Fatal("a settled idle editor did not end the turn")
	}
	turn := &nativeTurn{t: newRunnerTurn(2), cancelled: true, typing: true}
	turn.cancelConfirmed(screen.Working, true)
	if turn.cancelConfirmed(screen.Idle, false) || !turn.cancelConfirmed(screen.Idle, true) {
		t.Fatal("a cancel was confirmed by an unsettled reading, or not by a settled one")
	}
}

func TestNativeGoalTimesOutAsAFailedTurnAndLeavesTheAgentRunning(t *testing.T) {
	// Serial. This case changes the process environment.
	host, _, _ := reviewNativeTerminal(t, "")
	synctest.Test(t, func(t *testing.T) {
		var ended *linkv1.TurnEnded
		s := reviewNativeSession(t, host)
		s.r.opts.Emit = func(_ context.Context, event *linkv1.Event) (uint64, error) {
			ended = event.GetTurnEnded()
			return 1, nil
		}
		goal := &nativeTurn{t: newRunnerTurn(1), text: "Open the repository"}
		s.turn = goal
		started := time.Now()
		watchdog, stop := context.WithTimeout(t.Context(), 3*time.Minute)
		defer stop()
		if err := s.typeInitialGoal(watchdog, goal.text, goal); err != nil {
			t.Fatalf("goal timeout ended the start: %v", err)
		}
		if time.Since(started) != 2*time.Minute || ended.GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FAILED ||
			ended.GetTurn() != 1 || !strings.Contains(ended.GetErrorMessage(), "input box did not become empty") ||
			s.turn != nil || !goal.t.finished || s.l.endReason != 0 {
			t.Fatalf("goal after %v: report=%v, open=%v, finished=%t, agent end=%s", time.Since(started), ended, s.turn, goal.t.finished, s.l.endReason)
		}
	})
}

// TestNativeHooksContinueAfterTheProgramChangesSession holds that only the ready signal is bound to
// the session identifier of the start: the program names another session after /clear, and its
// hooks still begin and end the working state.
func TestNativeHooksContinueAfterTheProgramChangesSession(t *testing.T) {
	// Serial. This case changes the process environment.
	host, _, _ := reviewNativeTerminal(t, "")
	session := reviewNativeSession(t, host)
	session.id, session.ready = "original", make(chan struct{})
	session.observe(nativeSignal{kind: nativeSignalReady, session: "cleared"})
	select {
	case <-session.ready:
		t.Fatal("another session opened this start")
	default:
	}
	session.observe(nativeSignal{kind: nativeSignalReady, session: "original"})
	select {
	case <-session.ready:
	default:
		t.Fatal("the original session did not open")
	}
	session.observe(nativeSignal{kind: nativeSignalPrompt, session: "cleared"})
	if session.screenState.hook != nativeWorking {
		t.Fatal("a prompt hook after /clear did not start working")
	}
	session.observe(nativeSignal{kind: nativeSignalIdle, session: "cleared"})
	if session.screenState.hook != nativeIdle {
		t.Fatal("a stop hook after /clear did not end working")
	}
}

// TestNativeTurnIdentityFollowsHooksAfterTheProgramChangesSession holds that a turn's start and end
// begin a new turn identity for the inbox also after /clear, when the program's hooks name another
// session: the session applies those hooks, so a message that waits leaves at the next prompt, and
// that prompt resets the count of continued turns.
func TestNativeTurnIdentityFollowsHooksAfterTheProgramChangesSession(t *testing.T) {
	// Serial. This case changes the process environment.
	host, _, _ := reviewNativeTerminal(t, "")
	session := reviewNativeSession(t, host)
	session.id, session.adapter = "original", &nativeAdapter{signal: claudeNativeSignal}
	h := &nativeHookState{r: session.r, l: session.l, s: session, blocks: 3}
	hook := func(event string) {
		t.Helper()
		input := []byte(`{"hook_event_name":"` + event + `","session_id":"cleared","prompt":"After the clear."}`)
		if out, taken, _ := h.apply(t.Context(), session, input, nil, time.Now()); out != "" || len(taken) != 0 {
			t.Fatalf("the %s hook printed %q with %d messages", event, out, len(taken))
		}
	}
	waiting := func() *nativeMessage {
		t.Helper()
		m := &nativeMessage{item: 7, epoch: h.turnIdentity(), text: "Waiting.", placed: make(chan struct{})}
		if queued, delivered := h.enqueue(m); queued != m || delivered {
			t.Fatal("the message did not wait in the inbox")
		}
		return m
	}
	returned := func(m *nativeMessage, what string) {
		t.Helper()
		select {
		case <-m.placed:
			if m.outcome != nativeReturned {
				t.Fatalf("the message %s was placed as %d", what, m.outcome)
			}
		default:
			t.Fatalf("the message %s still waits", what)
		}
	}
	first, before := waiting(), h.turnIdentity()
	hook("UserPromptSubmit")
	if session.screenState.hook != nativeWorking || h.turnIdentity() == before || h.blocks != 0 {
		t.Fatalf("a prompt hook after /clear left the identity at %d and the count at %d", h.turnIdentity(), h.blocks)
	}
	returned(first, "of the turn before the prompt")
	before = h.turnIdentity()
	hook("Stop")
	if session.screenState.hook != nativeIdle || h.turnIdentity() == before {
		t.Fatal("a stop hook after /clear did not begin a new turn identity")
	}
}

// TestNativeCancelAndCloseOnlyEraseARestoredKeeperPrompt checks that a cancel erases only the
// keeper's own restored prompt, and that a close discards whatever the box holds with one Ctrl+C.
func TestNativeCancelAndCloseOnlyEraseARestoredKeeperPrompt(t *testing.T) {
	// Serial. This case changes the process environment.
	for _, tc := range []struct {
		name, expected, fixture string
		close                   bool
		erase                   string
	}{
		{name: "confirmed cancel", expected: "Say one word", erase: "\x15"},
		{name: "multiline cancel", expected: "Keep the first line.\nKeep the second line.", fixture: "restored-multiline", erase: "\x03"},
		{name: "wrapped cancel", expected: strings.TrimSpace(strings.Repeat("Text that wraps across the terminal. ", 5)), fixture: "restored-wrapped", erase: "\x03"},
		{name: "different draft on cancel", expected: "Different text"},
		// A stop or a change of mode discards any unsent text with one Ctrl+C before /exit (issue 1913).
		{name: "close", expected: "Say one word", close: true, erase: "\x03"},
		{name: "owner draft on close", expected: "Different text", close: true, erase: "\x03"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. This case changes the process environment.
			fixture := tc.fixture
			if fixture == "" {
				fixture = "cancelled"
			}
			host, program, draw := reviewNativeTerminal(t, fixture)
			s := reviewNativeSession(t, host)
			turn := &nativeTurn{t: newRunnerTurn(1), text: tc.expected, prompt: nativePrompt{text: tc.expected},
				cancelled: true, cancelDone: make(chan struct{})}
			s.screenState.typed = nativeEditorPrompt{turn: turn}
			if !tc.close {
				close(turn.cancelDone)
				if result, err := s.awaitNativeCancel(t.Context(), turn, time.Second); err != nil || result != actionDone {
					t.Fatalf("cancel result = %v, %v", result, err)
				}
				assertNativeEditorBytes(t, program, tc.erase)
				return
			}
			if tc.erase == "" {
				s.close(t.Context(), 10*time.Millisecond)
				assertNativeEditorBytes(t, program, "")
				return
			}
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				s.close(t.Context(), 3*time.Second)
			}()
			assertNativeEditorBytes(t, program, tc.erase)
			draw("cleared")
			line := readNativeEditorBytes(t, program, len("/exit\r"))
			if line != "/exit\r" {
				t.Fatalf("bytes after clearing = %q, want /exit and Return", line)
			}
			close(s.exited)
			<-closed
		})
	}
}

func assertNativeEditorBytes(t *testing.T, program *os.File, erase string) {
	t.Helper()
	if erase != "" {
		if got := readNativeEditorBytes(t, program, 1); got != erase {
			t.Fatalf("editor erase = %q, want %q", got, erase)
		}
		return
	}
	var b [1]byte
	if fd, err := program.SyscallConn(); err == nil {
		var n int
		var readErr error
		if err := fd.Control(func(raw uintptr) {
			n, readErr = unix.Read(int(raw), b[:])
		}); err == nil && n <= 0 && readErr == unix.EAGAIN {
			return
		}
	}
	t.Fatalf("the keeper sent input over an owner's draft: %q", b[:])
}

func readNativeEditorBytes(t *testing.T, program *os.File, size int) string {
	t.Helper()
	if err := program.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	defer program.SetReadDeadline(time.Time{})
	buf := make([]byte, size)
	if _, err := io.ReadFull(program, buf); err != nil {
		t.Fatalf("read editor input: %v", err)
	}
	return string(buf)
}

func reviewNativeSession(t *testing.T, host *terminal.AgentHost) *nativeSession {
	t.Helper()
	started := make(chan struct{})
	close(started)
	return &nativeSession{r: &Runner{ctx: t.Context(), opts: Options{NewCancelTimer: func(wait time.Duration) (<-chan time.Time, func()) {
		clock := time.NewTimer(wait)
		return clock.C, func() { clock.Stop() }
	}}}, l: &lead{startNumber: started}, host: host, exited: make(chan struct{})}
}

func reviewNativeTerminal(t *testing.T, initial string) (*terminal.AgentHost, *os.File, func(string)) {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", os.TempDir())
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { master.Close(); tty.Close() })
	if err := pty.Setsize(master, &pty.Winsize{Cols: 120, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	mode := exec.Command("stty", "raw", "-echo")
	mode.Stdin = tty
	if err := mode.Run(); err != nil {
		t.Fatal(err)
	}
	program, err := os.OpenFile(tty.Name(), os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { program.Close() })
	state := t.TempDir()
	host, err := terminal.ServeAgent(terminal.AgentOptions{ID: "review", Agent: "agent", Records: terminal.RecordsFolder(state),
		Folder: state, Master: master, Rules: screen.ForHarness("claude")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.End(0) })
	draw := func(name string) {
		t.Helper()
		data, err := os.ReadFile("../screen/testdata/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var recorded string
		if err := json.Unmarshal(data, &recorded); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tty, "\x1bc"+recorded); err != nil {
			t.Fatal(err)
		}
		occupied := name == "cancelled" || strings.HasPrefix(name, "restored-")
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if drawn := host.Screen(); drawn.State == screen.Idle && (occupied && drawn.EditorText != "" || !occupied && drawn.Input == screen.Empty) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("the keeper did not read the %q recording: %+v", name, host.Screen())
	}
	if initial != "" {
		draw(initial)
	}
	return host, program, draw
}
