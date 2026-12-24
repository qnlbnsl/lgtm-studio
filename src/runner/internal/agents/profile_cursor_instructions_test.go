package agents

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Issue 2138: exercise the runner launch without inventing an approved Cursor lead.
// The scripted adapter checks the actual first prompt, after the agent supervisor has fetched
// the server instructions and selected and expanded the approved repository file.
func TestCursorLaunchReceivesTheApprovedRepositoryInstructions(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	const instructions = "The composed global and project guardrails."
	const rules = "The shared repository rule.\n"
	for _, test := range []struct {
		name     string
		files    map[string]string
		selected string
		approved string
		given    string
	}{
		{"AGENTS wins", map[string]string{"AGENTS.md": rules, "CLAUDE.md": "Other rules.\n"}, "AGENTS.md", rules, rules},
		{"CLAUDE fallback", map[string]string{"CLAUDE.md": rules}, "CLAUDE.md", rules, rules},
		{"AGENTS imports", map[string]string{"AGENTS.md": "@rules.md\n", "rules.md": rules}, "AGENTS.md", rules, rules},
		{"CLAUDE imports", map[string]string{"CLAUDE.md": "@rules.md\n", "rules.md": rules}, "CLAUDE.md", rules, rules},
		{"automatic", map[string]string{"AGENTS.md": rules}, "AGENTS.md", "", rules},
		{"unapproved fallback", map[string]string{"CLAUDE.md": rules}, "CLAUDE.md", "", ""},
		{"changed import", map[string]string{"AGENTS.md": "@rules.md\n", "rules.md": "Changed rule.\n"}, "AGENTS.md", rules, "Changed rule.\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			caller := &fakeInstructions{replies: []fakeInstructionsReply{{text: instructions}}}
			f := newRunnerFixture(t, build, 1, func(opts *Options) { opts.Instructions = caller })
			dir := f.repo(t, "lead")
			for name, text := range test.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want := instructions
			if test.given != "" {
				want += "\n\n" + test.given
			}
			choices := []acpFields{acpSelect("mode", "mode", "agent", acpChoice("ask", "Ask"), acpChoice("agent", "Agent"))}
			script := acpScript{}.open(choices).config("mode", "agent", choices).
				expect("session/prompt", acpFields{"sessionId": acpFixtureSession, "prompt": []acpFields{
					{"type": "text", "text": "[Role instructions] " + want},
					{"type": "text", "text": runnerGoal},
				}}).reply(acpFields{"stopReason": "end_turn"}).wait("stay")
			f.script(t, runnerStart, script, false)
			f.mu.Lock()
			launch := f.launch[runnerStart]
			launch.Harness = cursorHarness
			f.launch[runnerStart] = launch
			f.mu.Unlock()
			command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
			request := command.GetStartAgent()
			request.Harness = cursorHarness
			request.InstructionsSha256 = instructionsStart(instructions).GetInstructionsSha256()
			if test.approved != "" {
				request.ApprovedRepositoryFiles = [][]byte{sum(test.approved)}
			}
			f.admit(t, command, nil).require(t, runnerDone)
			started := f.waitReport(t, func(event *linkv1.Event) bool { return event.GetAgentStarted() != nil }).GetAgentStarted()
			file := started.GetRepositoryFile()
			if file.GetName() != test.selected || file.GetGiven() != (test.given != "") {
				t.Fatalf("The Cursor start reported the wrong repository selection: %v.", file)
			}
			folder, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer folder.Close()
			for _, harness := range []string{claudeHarness, codexHarness, antigravityHarness} {
				report, given := readRepositoryFile(folder, harness, request.GetApprovedRepositoryFiles())
				if given != test.given || report.GetName() != file.GetName() ||
					report.GetSize() != file.GetSize() || !bytes.Equal(report.GetSha256(), file.GetSha256()) ||
					report.GetGiven() != file.GetGiven() || report.GetText() != file.GetText() {
					t.Fatalf("%s and Cursor did not receive the same approved repository text.", harness)
				}
			}
			f.turnEnded(t, runnerStart, 1, runnerFinished)
		})
	}
}
