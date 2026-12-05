package screen

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestClaudeRulesOnRecordedScreens(t *testing.T) {
	rules := ForHarness("claude")
	if rules.Version() != "2.1.331" {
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
		{name: "dialog", state: Waiting, dialog: "Quick safety check: Is this a project you created or one you trust?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
