package terminal

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

// The tests below follow what the pinned Claude Code program did in the real-program check of issue
// 1913 (docs/research/2026-12-05-real-claude-code-findings.md).

// TestAgentEditorCountsOnlyASettledReading checks that an empty editor counts only on two readings
// at least screen.Settle apart: the pinned program draws an idle, empty editor for 10 to 40
// milliseconds when a permission dialog closes inside a turn.
func TestAgentEditorCountsOnlyASettledReading(t *testing.T) {
	t.Parallel()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a}}
	if h.EmptyInput() {
		t.Fatal("an empty editor counted on its first reading")
	}
	if _, settled := h.SettledScreen(); settled {
		t.Fatal("the first reading of the screen counted as settled")
	}
	quietEditor(a)
	if !h.EmptyInput() {
		t.Fatal("an empty editor that stayed did not count")
	}
	a.keep([]byte("\x1b[2J"))
	a.keep(reviewEmptyEditor())
	a.screen.EditorInput().EmptySince = time.Now().Add(-time.Second)
	if h.EmptyInput() {
		t.Fatal("an empty editor counted right after another state was read")
	}
}

// TestAgentCtrlUMayLeaveADraft checks contradiction 12: one Ctrl+U erases one row of a draft of
// several rows, so it leaves the draft check to the owner's quiet time.
func TestAgentCtrlUMayLeaveADraft(t *testing.T) {
	t.Parallel()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a}}
	a.noteOwnerInput([]byte("row one\nrow two\nrow three"))
	a.keep(redrawnEditor("⏵⏵ auto mode on", "row one", "row two", "row three"))
	if a.drawn.Input != screen.Occupied || a.ownerPending {
		t.Fatalf("the draft of three rows was read as %+v", a.drawn)
	}
	a.noteOwnerInput([]byte("\x15"))
	a.keep(redrawnEditor("⏵⏵ auto mode on", ""))
	input := a.screen.EditorInput()
	input.ReadSince, input.EmptySince = time.Now().Add(-200*time.Millisecond), time.Now().Add(-200*time.Millisecond)
	if h.EmptyInput() {
		t.Fatal("one Ctrl+U was taken as the erasure of a draft of several rows")
	}
	quietEditor(a)
	if !h.EmptyInput() {
		t.Fatal("the editor that stayed empty after the owner's quiet time did not count")
	}
}

// TestAgentRestoredLongPromptIsItsPlaceholder checks that the keeper recognises its long prompt
// when the pinned editor draws it as a placeholder after an interrupt.
func TestAgentRestoredLongPromptIsItsPlaceholder(t *testing.T) {
	t.Parallel()
	long := "line 1\nline 2\nline 3\nline 4"
	if !matchesRestoredInput("[Pasted text #1 +3 lines]", long) ||
		!matchesRestoredInput("[Pasted text #7]", strings.Repeat("word ", 180)) {
		t.Fatal("the placeholder of a long prompt did not match the prompt")
	}
	if matchesRestoredInput("[Pasted text #1 +3 lines]", "Say one word") {
		t.Fatal("the placeholder matched a short prompt")
	}
}

// TestAgentTypesExitIntoAWorkingProgram checks contradictions 6 and 12: /exit, which the keeper
// types on purpose, goes into an empty editor also during a turn, because the pinned program ends
// on it then; a message waits for an idle editor. One Ctrl+C discards a draft, and the drawn state
// counts again only after the program drew it anew, so no second Ctrl+C follows at once.
func TestAgentTypesExitIntoAWorkingProgram(t *testing.T) {
	t.Parallel()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	raw := exec.Command("stty", "raw", "-echo")
	raw.Stdin = program
	if err := raw.Run(); err != nil {
		t.Fatal(err)
	}
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a, master: master}}
	a.keep(redrawnEditor("⏵⏵ auto mode on · esc to interrupt", ""))
	quietEditor(a)
	if a.drawn.State != screen.Working || a.drawn.Input != screen.Empty {
		t.Fatalf("the working editor was read as %+v", a.drawn)
	}
	allowed := func() bool { return true }
	none := func() error { return nil }
	if typed, _, _ := h.SubmitIfEmpty(func(int) []byte { return []byte("A message.") }, allowed, none, 0); typed {
		t.Fatal("a message was typed into a working turn")
	}
	if typed, err := h.SubmitCommandIfEmpty([]byte("/exit"), allowed, none); !typed || err != nil {
		t.Fatalf("/exit was not typed into a working turn: %v", err)
	}
	if got := readFrom(t, program, "/exit\r"); !strings.HasSuffix(got, "/exit\r") {
		t.Fatalf("the program read %q", got)
	}
	// The owner types a draft during the turn, and the program draws it.
	a.keep(redrawnEditor("⏵⏵ auto mode on", "a draft"))
	quietEditor(a)
	if !h.DiscardDraft() {
		t.Fatalf("the Ctrl+C was not written for %+v", a.drawn)
	}
	if drawn, settled := h.SettledScreen(); settled || drawn.State != screen.Unknown {
		t.Fatalf("the screen counted %+v before the program drew it anew", drawn)
	}
	if got := readFrom(t, program, "\x03"); got != "\x03" {
		t.Fatalf("the program read %q", got)
	}
}

// redrawnEditor draws the editor over the one that reviewAgentTerminal drew, row by row, with the
// cursor at the end of the draft's last row.
func redrawnEditor(footer string, rows ...string) []byte {
	border := strings.Repeat("─", 28)
	var b strings.Builder
	b.WriteString("\x1b[H" + border + "\x1b[K")
	for i, row := range rows {
		lead := "  "
		if i == 0 {
			lead = "❯\u00a0"
		}
		b.WriteString("\r\n" + lead + row + "\x1b[K")
	}
	b.WriteString("\r\n" + border + "\x1b[K\r\n" + footer + "\x1b[K\x1b[J")
	last := rows[len(rows)-1]
	b.WriteString("\x1b[" + strconv.Itoa(len(rows)+1) + ";" + strconv.Itoa(3+len(last)) + "H")
	return []byte(b.String())
}

// TestAgentCloseDiscardsAHiddenSpaceDraft checks finding 9 of the review of issue 1913, part A. A
// space of the owner before a cursor that a cursor key moved to the start of the editor is drawn
// like an empty editor. The close then discards it with one Ctrl+C, because the terminal knows of
// the draft, and presses nothing into an editor that holds nothing.
func TestAgentCloseDiscardsAHiddenSpaceDraft(t *testing.T) {
	t.Parallel()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	raw := exec.Command("stty", "raw", "-echo")
	raw.Stdin = program
	if err := raw.Run(); err != nil {
		t.Fatal(err)
	}
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a, master: master}}
	quietEditor(a)
	if h.DiscardDraft() {
		t.Fatal("a Ctrl+C was pressed into an empty editor")
	}
	a.noteOwnerInput([]byte(" "))
	a.noteOwnerInput([]byte("\x01"))
	a.keep(reviewEmptyEditor())
	quietEditor(a)
	if a.drawn.Input != screen.Empty || h.EmptyInput() {
		t.Fatalf("the hidden draft was read as %+v, and as empty: %t", a.drawn, h.EmptyInput())
	}
	if !h.DiscardDraft() {
		t.Fatal("the hidden draft was not discarded")
	}
	if got := readFrom(t, program, "\x03"); got != "\x03" {
		t.Fatalf("the program read %q", got)
	}
	a.keep(reviewEmptyEditor())
	quietEditor(a)
	if !h.EmptyInput() {
		t.Fatal("the editor did not count as empty after the discard")
	}
}

// TestAgentResizeWaitsForTheKeepersTyping checks finding 9 of the second review of issue 1913, part
// A: the program decides the form of a paste by its rows, so a resize that arrives while the keeper
// types a prompt waits until the prompt's Return, and the rows that chose the form stay the rows of
// the program's screen until then.
func TestAgentResizeWaitsForTheKeepersTyping(t *testing.T) {
	t.Parallel()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	raw := exec.Command("stty", "raw", "-echo")
	raw.Stdin = program
	if err := raw.Run(); err != nil {
		t.Fatal(err)
	}
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a, master: master}}
	quietEditor(a)
	before := a.screen.Rows()
	resized := make(chan error, 1)
	typed, _, err := h.SubmitIfEmpty(func(rows int) []byte {
		if rows != before {
			t.Errorf("the form was chosen for %d rows, want %d", rows, before)
		}
		return []byte("A message.")
	}, func() bool { return true }, func() error {
		go func() { resized <- h.Resize(100, MinRows) }()
		select {
		case <-resized:
			t.Error("the terminal was resized while the keeper typed its prompt")
		case <-time.After(100 * time.Millisecond):
		}
		return nil
	}, 0)
	if !typed || err != nil {
		t.Fatalf("the prompt was typed %t: %v", typed, err)
	}
	if got := readFrom(t, program, "A message.\r"); got != "A message.\r" {
		t.Fatalf("the program read %q", got)
	}
	select {
	case err := <-resized:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the resize did not follow the prompt's Return")
	}
	if a.screen.Rows() != MinRows {
		t.Fatalf("the screen has %d rows after the resize", a.screen.Rows())
	}
}
