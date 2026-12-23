package screen

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestClaudeRulesOnRecordedScreens(t *testing.T) {
	t.Parallel()
	rules := ForHarness("claude")
	if rules.Version() != "2.1.355" {
		t.Fatalf("unexpected version %q", rules.Version())
	}
	for _, tc := range []struct {
		name       string
		state      State
		input      Input
		blankDraft bool
		overlay    bool
		dialog     string
	}{
		{name: "idle", state: Idle, input: Empty},
		{name: "startup-hint", state: Idle, input: Empty},
		{name: "error", state: Idle, input: Empty},
		{name: "question", state: Waiting, dialog: "Which fixture option should be selected?"},
		{name: "draft", state: Idle, input: Occupied},
		{name: "space-draft", state: Idle, input: Occupied, blankDraft: true},
		// At the beginning of a single-space draft, the screen looks empty. The terminal
		// keeper also checks whether the owner moved the cursor over an existing draft.
		{name: "space-home", state: Idle, input: Empty},
		{name: "cleared", state: Idle, input: Empty},
		{name: "working", state: Working, input: Empty},
		{name: "cancelled", state: Idle, input: Occupied},
		{name: "model", overlay: true},
		{name: "model-switch", overlay: true},
		{name: "permission-proceed", state: Waiting, dialog: "Do you want to proceed?"},
		{name: "exit-plan", state: Waiting, dialog: "Exit plan mode?"},
		{name: "dialog", state: Waiting, dialog: "Quick safety check: Is this a project you created or one you trust?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile("testdata/" + tc.name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var recorded string
			if err := json.Unmarshal(data, &recorded); err != nil {
				t.Fatal(err)
			}
			s := New(120, 40)
			for start := 0; start < len(recorded); start += 17 {
				s.Feed([]byte(recorded[start:min(start+17, len(recorded))]))
			}
			got := rules.Read(s)
			if got.State != tc.state || got.Input != tc.input || got.BlankDraft != tc.blankDraft || got.Overlay != tc.overlay ||
				!strings.Contains(got.Dialog, tc.dialog) || tc.dialog == "" && got.Dialog != "" {
				t.Fatalf("observation = %+v, want %+v; screen %q", got, tc, s.Lines(40))
			}
		})
	}
	s := New(120, 40)
	s.Feed([]byte("Select model\r\n❯\u00a0\r\n"))
	if got := rules.Read(s); got != (Observation{}) {
		t.Fatalf("ordinary output gives %+v", got)
	}
}

func TestClaudeDraftAtStartOfEditor(t *testing.T) {
	t.Parallel()
	for _, draft := range []string{
		"\x1b[7mC\x1b[27mheck the result",
		"\x1b[7mC\x1b[27m\x1b[38;5;2mheck the result\x1b[39m",
		"\x1b[7mC\x1b[27m\x1b[2mheck\x1b[22m the result",
	} {
		s := New(80, 12)
		s.Feed([]byte("────────\r\n❯\u00a0" + draft + "\r\n────────\r\n? for shortcuts\x1b[2;3H"))
		if got := ForHarness("claude").Read(s); got.State != Idle || got.Input != Occupied {
			t.Errorf("draft %q gave %+v", draft, got)
		}
	}
}

func TestClaudeReadsTheRestoredPrompt(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"cancelled": "Say one word", "cleared": "", "space-home": "", "model": "", "cleared-multiline": "",
		"restored-multiline": "Keep the first line.\nKeep the second line.",
		"restored-wrapped":   "Text that wraps across the terminal. Text that wraps across the terminal. Text that wraps across the terminal. Text\nthat wraps across the terminal. Text that wraps across the terminal.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile("testdata/" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var recorded string
			if err := json.Unmarshal(data, &recorded); err != nil {
				t.Fatal(err)
			}
			s := New(120, 40)
			s.Feed([]byte(recorded))
			if got := ForHarness("claude").Read(s).EditorText; got != want {
				t.Fatalf("editor text = %q, want %q (cursor %+v)", got, want, s.active().cursor)
			}
		})
	}
}

func TestClaudeReadsNoPromptUnlessTheCursorEndsIt(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ recording, after string }{
		"cursor inside the text":        {"cancelled", "\x1b[38;8H"},
		"cursor on an earlier row":      {"restored-multiline", "\x1b[37;10H"},
		"text in a continuation margin": {"restored-multiline", "\x1b[38;1Hx\x1b[38;24H"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile("testdata/" + tc.recording + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var recorded string
			if err := json.Unmarshal(data, &recorded); err != nil {
				t.Fatal(err)
			}
			s := New(120, 40)
			s.Feed([]byte(recorded + tc.after))
			if got := ForHarness("claude").Read(s); got.State != Idle || got.Input != Occupied || got.EditorText != "" {
				t.Fatalf("observation = %+v, want an occupied editor without a verified text", got)
			}
		})
	}
}

func TestClaudeReadsWrittenSpacesBeforeANewline(t *testing.T) {
	t.Parallel()
	s := New(80, 24)
	border := strings.Repeat("─", 28)
	s.Feed([]byte("\x1b[2J\x1b[H" + border + "\r\n❯ first  \r\n  second \r\n" +
		border + "\r\n⏵⏵ auto mode on\x1b[3;10H"))
	if got := ForHarness("claude").Read(s).EditorText; got != "first  \nsecond " {
		t.Fatalf("The editor drew %q, want the written spaces and no terminal padding.", got)
	}
}
