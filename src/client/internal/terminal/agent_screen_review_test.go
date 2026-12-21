package terminal

import (
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

func TestAgentInputRecoversWhenKeysLeaveTheEditorEmpty(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]string{
		"up": "\x1b[A", "down": "\x1b[B", "tab": "\t", "redraw": "\x0c", "interrupt": "\x03", "search": "\x12",
		"two arrows": "\x1b[A\x1b[B", "OSC answer": "\x1b]10;rgb:ff/ff/ff\x1b\\", "DCS answer": "\x1bP1$r0m\x1b\\",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := reviewAgentTerminal()
			h := &AgentHost{k: &keeper{agent: a}}
			a.noteOwnerInput([]byte(key))
			a.noteOwnerInput([]byte("\x01"))
			if h.EmptyInput() {
				t.Fatal("the keeper accepted an empty screen immediately after input")
			}
			quietEditor(a)
			if !h.EmptyInput() || a.ownerPending || a.ownerBlank {
				t.Fatal("the idle, empty editor still holds the prompt")
			}
		})
	}
}

func TestAgentQuietEditorWaitRestartsOnKeysAndUnknownScreens(t *testing.T) {
	t.Parallel()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a}}
	a.noteOwnerInput([]byte("\t"))
	quietEditor(a)
	a.noteOwnerInput([]byte("\x1b[B"))
	if h.EmptyInput() {
		t.Fatal("the keeper reused the quiet period before the latest key")
	}
	quietEditor(a)
	a.keep([]byte("\x1b[2J"))
	a.keep(reviewEmptyEditor())
	if h.EmptyInput() {
		t.Fatal("an unrecognized screen counted as a quiet, empty editor")
	}
}

func TestAgentQuietEditorDoesNotReleaseAKnownWhitespaceDraft(t *testing.T) {
	t.Parallel()
	for _, keys := range []string{" \x01", " \x1b[D", "\x7f \x01"} {
		a := reviewAgentTerminal()
		h := &AgentHost{k: &keeper{agent: a}}
		a.noteOwnerInput([]byte(keys))
		quietEditor(a)
		if h.EmptyInput() {
			t.Fatalf("the keeper would type over the owner's whitespace draft after %q", keys)
		}
	}
}

func TestAgentQuietEditorForgetsClearedWhitespace(t *testing.T) {
	t.Parallel()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a}}
	a.noteOwnerInput([]byte(" "))
	a.noteOwnerInput([]byte("\x15"))
	a.keep(reviewEmptyEditor())
	a.noteOwnerInput([]byte("\x1b[A"))
	a.noteOwnerInput([]byte("\x01"))
	quietEditor(a)
	if !h.EmptyInput() {
		t.Fatal("a cleared whitespace draft still holds the prompt")
	}
}

func TestAgentQuietEditorForgetsASpaceThatTheOwnerErased(t *testing.T) {
	t.Parallel()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a}}
	a.noteOwnerInput([]byte(" "))
	a.keep([]byte("\x1b[2;4H"))
	if !a.drawn.BlankDraft {
		t.Fatalf("the space was not drawn as a blank draft: %+v", a.drawn)
	}
	a.noteOwnerInput([]byte("\x7f"))
	a.keep([]byte("\x1b[2;3H"))
	quietEditor(a)
	a.noteOwnerInput([]byte("\x1b[D"))
	quietEditor(a)
	if !h.EmptyInput() {
		t.Fatal("a space that the owner erased still holds the prompt")
	}
}

func TestAgentClearsARestoredPromptOnce(t *testing.T) {
	t.Parallel()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a, master: master}}
	prompt := "Keep the first line.\nKeep the second line."
	revision, _ := h.OwnerInput()
	a.drawn = screen.Observation{State: screen.Working, Input: screen.Occupied, EditorText: prompt}
	if h.ClearRestoredInput(prompt, revision) {
		t.Fatal("the keeper sent an erasure into a working turn")
	}
	restored := screen.Observation{State: screen.Idle, Input: screen.Occupied, EditorText: prompt}
	a.drawn = restored
	if !h.ClearRestoredInput(prompt, revision) {
		t.Fatal("the keeper left its restored prompt")
	}
	// The program can write other output before it draws the cleared editor.
	a.drawn = restored
	if h.ClearRestoredInput(prompt, revision) {
		t.Fatal("a second Ctrl+C would close the program")
	}
}

func TestAgentDoesNotClearTextThatTheKeeperTypedAgain(t *testing.T) {
	t.Parallel()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a, master: master}}
	cancelled, _ := h.OwnerInput()
	quietEditor(a)
	typed, _, err := h.SubmitIfEmpty(func(int) []byte { return []byte("Say one word") }, func() bool { return true }, func() error { return nil }, 0)
	if !typed || err != nil {
		t.Fatalf("typed = %t, %v", typed, err)
	}
	a.drawn = screen.Observation{State: screen.Idle, Input: screen.Occupied, EditorText: "Say one word"}
	if h.ClearRestoredInput("Say one word", cancelled) {
		t.Fatal("the record of an earlier cancelled turn erased after the return of a new prompt")
	}
}

func TestRestoredInputMatchesOnlyTheWholePrompt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		drawn, prompt string
		want          bool
	}{
		{"Say one word", "Say one word", true},
		{"Say one", "Say one word", false},
		{"Say one word", "Say one", false},
		{"", "Say one word", false},
		{"Keep the first line.\nKeep the second line.", "Keep the first line.\nKeep the second line.", true},
		{"wraps at a\nspace", "wraps at a space", true},
		{"wraps inside a wo\nrd", "wraps inside a word", true},
		{"Keep the first line.", "Keep the first line.\nKeep the second line.", false},
		{"Keep the first line.\nKeep the second line.", "Keep the first line.\n\nKeep the second line.", false},
		{"one\ntwo\nthree", "one\ntwo", false},
	} {
		if got := matchesRestoredInput(tc.drawn, tc.prompt); got != tc.want {
			t.Errorf("drawn %q against prompt %q = %t, want %t", tc.drawn, tc.prompt, got, tc.want)
		}
	}
}

func TestAgentDoesNotClearMatchingTextAfterOwnerInput(t *testing.T) {
	t.Parallel()
	master, program, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer program.Close()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a, master: master}}
	before, _ := h.OwnerInput()
	a.noteOwnerInput([]byte("\x01"))
	a.drawn = screen.Observation{State: screen.Idle, Input: screen.Occupied, EditorText: "Say one word"}
	if h.ClearRestoredInput("Say one word", before) {
		t.Fatal("the keeper cleared matching text after the owner used the editor")
	}
}

// quietEditor makes the editor's last reading and its emptiness a second old, as if the program
// had drawn nothing since.
func quietEditor(a *agentTerminal) {
	input := a.screen.EditorInput()
	input.EmptySince = time.Now().Add(-time.Second)
	input.ReadSince = input.EmptySince
}

func reviewAgentTerminal() *agentTerminal {
	a := &agentTerminal{screen: screen.New(80, 24), rules: screen.ForHarness("claude")}
	a.keep(reviewEmptyEditor())
	return a
}

func reviewEmptyEditor() []byte {
	border := strings.Repeat("─", 28)
	return []byte("\x1b[2J\x1b[H" + border + "\r\n❯ \r\n" + border + "\r\n⏵⏵ auto mode on\x1b[2;3H")
}

func TestAgentDoesNotDeliverInsideAnOwnerPaste(t *testing.T) {
	t.Parallel()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a}}
	for _, frame := range []string{"\x1b", "[20", "0~first chunk\n", "next chunk\x1b[2", "01"} {
		a.noteOwnerInput([]byte(frame))
		quietEditor(a)
		if h.EmptyInput() {
			t.Errorf("The editor accepted a delivery before the owner's paste closed, after %q.", frame)
		}
	}
	a.noteOwnerInput([]byte("~"))
	quietEditor(a)
	if !h.EmptyInput() {
		t.Fatal("The completed paste kept an empty editor ineligible.")
	}
}

func TestAgentCanDeliverAfterAnIsolatedEscape(t *testing.T) {
	t.Parallel()
	a := reviewAgentTerminal()
	h := &AgentHost{k: &keeper{agent: a}}
	a.noteOwnerInput([]byte("\x1b"))
	quietEditor(a)
	a.pasteEscapeAt = time.Now().Add(-ownerEscapeSettle)
	if !h.EmptyInput() {
		t.Fatal("An Escape past the program's recovery window kept the editor ineligible.")
	}
}
