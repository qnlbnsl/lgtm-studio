package requests

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestRequestAnswerRetainsItsSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	for _, decision := range []linkv1.RequestDecision{
		linkv1.RequestDecision_REQUEST_DECISION_ALLOW,
		linkv1.RequestDecision_REQUEST_DECISION_DENY,
	} {
		id := f.ask(t, lead, 1, command("make check"))
		number := f.number(t, id)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyRequestClosed(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestClosed{
				RequestClosed: &linkv1.RequestClosed{AgentId: lead.id, StartId: lead.start, RunId: lead.run, Request: number,
					TerminalDecision: decision.Enum()},
			}})
		})
		answer := f.request(t, id).GetAnswer()
		if !answer.GetInTerminal() || answer.GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER ||
			answer.GetDecision() != webv1.RequestDecision(decision) {
			t.Errorf("The terminal decision %v was recorded as %v.", decision, answer)
		}
	}

	id := f.ask(t, lead, 1, command("make check"))
	f.answer(t, "answer-on-card", id, allow(0))
	if answer := f.request(t, id).GetAnswer(); answer.GetInTerminal() || answer.GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER {
		t.Errorf("The card answer was recorded as %v.", answer)
	}
}
