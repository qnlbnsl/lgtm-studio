package agents

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestProjectChatChanges(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.lead, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "ignored\n")
	write("old", "gone")
	write("dirty", "old")
	f.run(t, f.lead, "add", ".gitignore", "old", "dirty")
	f.commit(t, "source")
	write("dirty", "someone's earlier edit")
	write("untouched", "unrelated change")
	r := &Runner{}
	l := &lead{checkout: f.openLead(t)}
	for _, other := range []linkv1.AgentToolSet{linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED, linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY} {
		l.toolScope = testScope{toolSet: other}.scope()
		if r.beginProjectChatTurn(t.Context(), l) != nil {
			t.Fatal("A different agent inspected the worktree for a chat.")
		}
	}
	l.toolScope = testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT}.scope()
	filter := OutputFilter{SafeKey: func(name string) bool { return !strings.Contains(name, "sensitive") }}
	turn := r.beginProjectChatTurn(t.Context(), l)
	write("dirty", "changed during this chat")
	write("added", "new")
	write("ignored", "skip")
	write("sensitive-key", "skip")
	if err := os.Remove(filepath.Join(f.lead, "old")); err != nil {
		t.Fatal(err)
	}
	report := new(linkv1.TurnEnded)
	turn.report(t.Context(), filter, report)
	if !slices.Equal(report.ProjectChatChangedPaths, []string{"added", "dirty", "old"}) || !report.ProjectChatChangesIncomplete {
		t.Fatalf("Unexpected change report %v.", report)
	}
	if staged := f.run(t, f.lead, "diff", "--cached", "--name-only"); staged != "" {
		t.Fatal("The observation changed the index.")
	}
	report = new(linkv1.TurnEnded)
	r.beginProjectChatTurn(t.Context(), l).report(t.Context(), filter, report)
	if len(report.ProjectChatChangedPaths) > 0 || report.ProjectChatChangesIncomplete {
		t.Fatal("An unchanged turn must leave the lead alone.")
	}
}

func TestProjectChatInteractiveTurnReport(t *testing.T) {
	t.Parallel()
	checkout := newWorktreeFixture(t)
	f := newTranscriptReviewFixture(t)
	f.l.toolScope = testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT}.scope()
	f.l.checkout = checkout.openLead(t)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Update a file."`)
	if err := os.WriteFile(filepath.Join(checkout.lead, "written.go"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	f.hook(t, `"hook_event_name":"Stop","last_assistant_message":"Updated."`)
	f.flushTranscriptEnd(true)
	for _, event := range f.events {
		if ended := event.GetTurnEnded(); ended != nil && ended.GetTerminalTurnId() != "" &&
			slices.Equal(ended.ProjectChatChangedPaths, []string{"written.go"}) {
			return
		}
	}
	t.Fatal("No changed path was attached to the terminal turn.")
}
