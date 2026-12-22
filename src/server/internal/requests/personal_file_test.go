package requests

import (
	"context"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Stage 2, part 9, sprint J: the action "Personal file". The tool request_personal_file stores a
// permission request of the action with the path, which no runner holds: it stays open past the
// agent's turn, it offers no rule, and an answer that names a rule is refused. The owner allows it
// once or denies it, also for an agent at Read only, and the answer reaches the agent as a message
// instead of a command.
func TestPersonalFileRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var told []string
	f.service.SetAgentMessages(func(_ context.Context, _ *store.Tx, _, agentID, _, text string) error {
		told = append(told, agentID+": "+text)
		return nil
	})
	lead := f.agent(t, "", levelReadOnly)

	ask := func(path string) string {
		t.Helper()
		var id string
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			id, err = f.service.AskPersonalFile(ctx, tx, f.machine, lead.id, path)
			return err
		})
		return id
	}
	state := func(id string) PersonalFileState {
		t.Helper()
		var got PersonalFileState
		err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			got, err = ReadPersonalFile(ctx, tx, id)
			return err
		})
		if err != nil {
			t.Fatalf("The request could not be read: %v", err)
		}
		return got
	}

	id := ask("notes/private.md")
	record := f.request(t, id)
	permission := record.GetPermission()
	if record.GetState() != webv1.RequestState_REQUEST_STATE_OPEN ||
		permission.GetAction() != webv1.RequestAction_REQUEST_ACTION_PERSONAL_FILE ||
		len(permission.GetFiles().GetPaths()) != 1 || permission.GetFiles().GetPaths()[0] != "notes/private.md" ||
		!strings.Contains(permission.GetTitle(), "notes/private.md") {
		t.Fatalf("The request shows as %v.", record)
	}
	if len(record.GetRuleOptions()) != 0 {
		t.Errorf("The request offers the rules %v, want none.", record.GetRuleOptions())
	}
	if got := state(id); got != PersonalFileOpen {
		t.Errorf("The new request reads as %v, want open.", got)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.TurnEnded(ctx, tx, lead.id, lead.start, 1)
	})
	f.requireOpen(t, id)

	f.requireRefused(t, id, allow(1), errNotOffered)
	before := f.commands.count()
	allowed := f.answer(t, "allow-personal", id, allow(0))
	if allowed.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED || allowed.GetRule() != nil {
		t.Errorf("The allowed request shows as %v.", allowed)
	}
	if f.commands.count() != before {
		t.Error("The answer queued a command; it reaches the agent as a message.")
	}
	if got := state(id); got != PersonalFileAllowed {
		t.Errorf("The allowed request reads as %v.", got)
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], lead.id+": The owner allowed") || !strings.Contains(told[0], "notes/private.md") {
		t.Errorf("The agent was told %q.", told)
	}

	denied := ask("notes/private.md")
	f.answer(t, "deny-personal", denied, deny(0))
	if got := state(denied); got != PersonalFileDenied {
		t.Errorf("The denied request reads as %v.", got)
	}
	if len(told) != 2 || !strings.Contains(told[1], "The owner denied") {
		t.Errorf("The agent was told %q.", told)
	}
	if got := state("0190a000-0000-7000-8000-00000000ffff"); got != PersonalFileMissing {
		t.Errorf("An unknown request reads as %v.", got)
	}
}
