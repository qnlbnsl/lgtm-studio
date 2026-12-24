package agents

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The recorded preflight of the interactive run mode with the pinned Claude Code program (item K1
// of docs/specs/2026-12-04-final-gaps-design.md). scripts/preflight/interactive.py wrote the
// fixtures in testdata/interactive/claude/ on a host, and this test proves what they record.

// preflightObservation is one line of observations.jsonl.
type preflightObservation struct {
	Phase           string   `json:"phase"`
	Event           string   `json:"event"`
	Hook            string   `json:"hook"`
	Session         string   `json:"session"`
	Source          string   `json:"source"`
	Prompt          string   `json:"prompt"`
	Dialogs         []string `json:"dialogs"`
	PromptBox       bool     `json:"promptBox"`
	PromptsOnScreen []string `json:"promptsOnScreen"`
	Method          string   `json:"method"`
	Accepted        bool     `json:"accepted"`
	ReplayedPrompts []string `json:"replayedPrompts"`
	Files           int      `json:"files"`
	Prompts         []string `json:"prompts"`
	Sessions        int      `json:"sessions"`
	ExitCode        *int     `json:"exitCode"`
	Program         string   `json:"program"`
	Adapter         string   `json:"adapter"`
}

var preflightPrompts = map[string]string{
	"native-start": "Reply with exactly the single word PLUM",
	"recovery":     "Reply with exactly the single word FIG",
	"give-back":    "Reply with exactly the single word PEAR",
	"acp-start":    "Reply with exactly the single word LIME",
	"take-over":    "Reply with exactly the single word KIWI",
}

func readPreflightLines(t *testing.T, name string, into func([]byte) error) {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", "interactive", "claude", name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 0, 1<<20), 8<<20)
	for lines.Scan() {
		if err := into(lines.Bytes()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestInteractivePreflightClaudeCode(t *testing.T) {
	t.Parallel()
	var observations []preflightObservation
	readPreflightLines(t, "observations.jsonl", func(line []byte) error {
		var entry preflightObservation
		err := json.Unmarshal(line, &entry)
		observations = append(observations, entry)
		return err
	})
	find := func(phase, event, hook string) []preflightObservation {
		var found []preflightObservation
		for _, entry := range observations {
			if entry.Phase == phase && entry.Event == event && (hook == "" || entry.Hook == hook) {
				found = append(found, entry)
			}
		}
		return found
	}
	one := func(phase, event, hook string) preflightObservation {
		t.Helper()
		found := find(phase, event, hook)
		if len(found) != 1 {
			t.Fatalf("phase %s: %d %s %s observations, want 1", phase, len(found), event, hook)
		}
		return found[0]
	}

	pin := one("pin", "pin", "")
	if pin.Adapter != adapterReleaseVersion || pin.Program != adapterCompanionVersion {
		t.Fatalf("preflight ran adapter %q with program %q, want the pinned %s with %s", pin.Adapter, pin.Program, adapterReleaseVersion, adapterCompanionVersion)
	}

	// Creation: the keeper chooses the session identifier, and the program starts on it.
	created := one("native-start", "hook", "SessionStart")
	if created.Source != "startup" || created.Session == "" {
		t.Fatalf("native start: %+v, want a startup on the chosen session", created)
	}
	native := []string{"native-start", "recovery", "take-over"}
	for _, phase := range native {
		// Initialisation: with the seeded profile, no dialog stands before the prompt box.
		if ready := one(phase, "ready", ""); len(ready.Dialogs) != 0 || !ready.PromptBox {
			t.Errorf("phase %s: ready %+v, want no dialog and a prompt box", phase, ready)
		}
		// Prompt delivery: the typed prompt reaches the program as one submitted prompt.
		if submitted := one(phase, "hook", "UserPromptSubmit"); submitted.Prompt != preflightPrompts[phase] {
			t.Errorf("phase %s: submitted %q, want %q", phase, submitted.Prompt, preflightPrompts[phase])
		}
		// Idle: each prompt ends in Stop or StopFailure, and the prompt box returns.
		idle := len(find(phase, "hook", "Stop")) + len(find(phase, "hook", "StopFailure"))
		if idle != 1 || !one(phase, "idle-screen", "").PromptBox {
			t.Errorf("phase %s: %d idle hooks, want 1 and a prompt box", phase, idle)
		}
	}

	// Recovery: after SIGKILL, a new program resumes the same session and shows its history.
	one("native-start", "killed", "")
	recovered := one("recovery", "hook", "SessionStart")
	if recovered.Source != "resume" || recovered.Session != created.Session {
		t.Errorf("recovery: %+v, want a resume of %s", recovered, created.Session)
	}
	if !slices.Contains(one("recovery", "history", "").PromptsOnScreen, preflightPrompts["native-start"]) {
		t.Error("recovery: the earlier prompt is not on the screen")
	}
	for _, phase := range []string{"recovery", "take-over"} {
		if closed := one(phase, "closed", ""); closed.ExitCode == nil || *closed.ExitCode != 0 {
			t.Errorf("phase %s: /exit gave %+v, want exit code 0", phase, closed)
		}
		if one(phase, "hook", "SessionEnd").Session == "" {
			t.Errorf("phase %s: SessionEnd names no session", phase)
		}
	}

	// Give back: the adapter resumes the native session, and one transcript holds every turn.
	resumed := one("give-back", "acp", "")
	if resumed.Method != acpResumeMethod || !resumed.Accepted || resumed.Session != created.Session {
		t.Errorf("give back: %+v, want an accepted %s of %s", resumed, acpResumeMethod, created.Session)
	}
	transcript := one("give-back", "transcript", "")
	want := []string{preflightPrompts["native-start"], preflightPrompts["recovery"], preflightPrompts["give-back"]}
	if transcript.Files != 1 || transcript.Sessions != 1 || !slices.Equal(transcript.Prompts, want) {
		t.Errorf("give back: transcript %+v, want one file of one session with %q", transcript, want)
	}

	// Take over: the program resumes a session that the adapter created, and the adapter loads
	// it again with the owner's turn in its history.
	started := one("acp-start", "acp", "")
	if started.Method != "session/new" || !started.Accepted || started.Session == created.Session {
		t.Fatalf("ACP start: %+v, want a new session", started)
	}
	taken := one("take-over", "hook", "SessionStart")
	if taken.Source != "resume" || taken.Session != started.Session {
		t.Errorf("take over: %+v, want a resume of %s", taken, started.Session)
	}
	loaded := one("take-over", "acp", "")
	wantReplay := []string{preflightPrompts["acp-start"], preflightPrompts["take-over"]}
	if loaded.Method != acpLoadMethod || !loaded.Accepted || !slices.Equal(loaded.ReplayedPrompts, wantReplay) {
		t.Errorf("take over: load %+v, want a replay of %q", loaded, wantReplay)
	}
}

// TestInteractivePreflightClaudeCodeFrames checks the recorded adapter frames behind the give
// back and the take over: the resume and the load name the sessions of the observations, and the
// load replays the owner's native prompt.
func TestInteractivePreflightClaudeCodeFrames(t *testing.T) {
	t.Parallel()
	type frame struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			SessionID string `json:"sessionId"`
			Update    struct {
				Kind    string `json:"sessionUpdate"`
				Content struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"update"`
		} `json:"params"`
	}
	opened := map[string]string{}
	var replayed []string
	readPreflightLines(t, "acp.jsonl", func(line []byte) error {
		var entry frame
		if err := json.Unmarshal(line, &entry); err != nil {
			return err
		}
		switch entry.Method {
		case acpResumeMethod, acpLoadMethod:
			opened[entry.Method] = entry.Params.SessionID
		case "session/update":
			if entry.Params.Update.Kind == "user_message_chunk" {
				replayed = append(replayed, entry.Params.Update.Content.Text)
			}
		}
		return nil
	})
	if opened[acpResumeMethod] != "session-1" || opened[acpLoadMethod] != "session-2" {
		t.Fatalf("frames open %v, want a resume of session-1 and a load of session-2", opened)
	}
	if !slices.Contains(replayed, preflightPrompts["take-over"]) {
		t.Fatalf("the load replays %q, want the owner's native prompt", replayed)
	}
}
