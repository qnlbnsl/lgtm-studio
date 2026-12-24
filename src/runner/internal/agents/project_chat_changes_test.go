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
	// Every other agent reports only whether its turn changed a file or the commit.
	for _, other := range []linkv1.AgentToolSet{linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED, linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY} {
		l.toolSet = other
		for name, change := range map[string]func(){
			"nothing":          func() {},
			"an ignored file":  func() { write("ignored", string(other.String())) },
			"a file":           func() { write("dirty", "an edit of "+other.String()) },
			"only the commit":  func() { f.commit(t, other.String()) },
			"a file and a new": func() { write("new "+other.String(), "new") },
		} {
			turn, ended := r.beginCheckoutTurn(t.Context(), l), new(linkv1.TurnEnded)
			change()
			turn.report(t.Context(), OutputFilter{}, ended)
			if want := name != "nothing" && name != "an ignored file"; ended.CheckoutChanged != want || len(ended.ProjectChatChangedPaths) != 0 || ended.ProjectChatChangesIncomplete {
				t.Fatalf("The turn that changed %s reported %v.", name, ended)
			}
		}
	}
	write("dirty", "someone's earlier edit")
	l.toolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT
	filter := OutputFilter{SafeKey: func(name string) bool { return !strings.Contains(name, "sensitive") }}
	turn := r.beginCheckoutTurn(t.Context(), l)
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
	r.beginCheckoutTurn(t.Context(), l).report(t.Context(), filter, report)
	if len(report.ProjectChatChangedPaths) > 0 || report.ProjectChatChangesIncomplete {
		t.Fatal("An unchanged turn must leave the lead alone.")
	}
}

func TestProjectChatInteractiveTurnReport(t *testing.T) {
	t.Parallel()
	checkout := newWorktreeFixture(t)
	f := newTranscriptReviewFixture(t)
	f.l.toolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT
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
