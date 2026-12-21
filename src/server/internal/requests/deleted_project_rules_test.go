package requests

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestDeletedProjectRulesCannotAnswer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	const commandText = "go test ./example"
	rule := f.answer(t, "make-deleted-project-rule", f.ask(t, lead, 1, command(commandText)), allow(1)).GetRule()
	if rule == nil {
		t.Fatal("The fixture did not make a standing rule.")
	}

	f.settings(t, "pause-rule-answers", false)
	id := f.ask(t, lead, 1, command(commandText))
	f.settings(t, "resume-rule-answers", true)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		// Keep a matching request to exercise rule matching independently of an agent's stop.
		_, err := tx.Exec(ctx, "UPDATE projects SET archived = true, deleted = true WHERE id = $1", f.project)
		return err
	})
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		rules, err := readActiveRules(ctx, tx, f.project, rule.GetId())
		if len(rules) != 0 {
			t.Errorf("Loading a single rule from a deleted project returned %v.", rules)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		requests, err := readStored(ctx, tx, "WHERE q.id = $1", id)
		if err != nil {
			return err
		}
		answered, err := f.service.answerByRule(ctx, tx, false, requests[0], nil)
		if answered {
			t.Error("A rule of the deleted project answered the matching request.")
		}
		return err
	})
}
