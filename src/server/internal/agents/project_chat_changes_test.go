package agents

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestProjectChatChangesStayInLeadThread(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	parent := f.idleLead(t, f.connected)
	for _, role := range []string{"project_chat", "repository_chat", "global_chat"} {
		chat := f.seedIdleTestChat(t, parent, role, "working")
		report := &linkv1.TurnEnded{
			AgentId: chat.agent, StartId: chat.start, RunId: chat.run, Turn: 1,
			Outcome:                 linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
			ProjectChatChangedPaths: []string{"docs/a.md", "src/b.go"},
		}
		for range 2 {
			f.apply(t, chat.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyTurnEnded(ctx, tx, chat.machine, report)
			})
		}
	}
	notes := storetest.Rows[string](t, f.observer, `
SELECT note_subject FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2`,
		parent.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_PROJECT_CHAT_CHANGES)
	if len(notes) != 1 || notes[0] != `"docs/a.md", "src/b.go"` {
		t.Fatalf("Unexpected project lead notices %q.", notes)
	}
	if len(f.agentCommands(t, parent, link.CommandPrompt)) > 0 ||
		!storetest.Scalar[bool](t, f.observer, "SELECT state = 'idle' AND last_turn = 1 FROM agents WHERE id = $1", parent.agent) {
		t.Fatal("The note started a turn for the project lead.")
	}
}

func TestProjectChatSubjectBounds(t *testing.T) {
	t.Parallel()
	subject := projectChatSubject(&linkv1.TurnEnded{
		ProjectChatChangedPaths: []string{"../outside", "a\nb", ".git/HEAD", strings.Repeat("é", 520)},
	})
	if subject != `"a\nb", …` || len(subject) > maxNoteSubject {
		t.Fatalf("Expected one quoted filename and an omission mark, got %q.", subject)
	}
}
