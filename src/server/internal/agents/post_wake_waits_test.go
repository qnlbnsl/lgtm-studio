package agents

import (
	"context"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The wake of a post follows survival's rules for messages (design of 2026-12-01 on teams, tasks
// and the build loop, part 1): a wake that its agent cannot receive now waits in the queue of
// notices, and the server delivers it, with its post's identifier, once the agent can receive it.
// An agent that the machine does not have is not woken, and nothing waits for it.
func TestWakeWaitsForTheAgent(t *testing.T) {
	f := newActionsFixture(t)
	author := f.idleLead(t, f.connected)
	machine := f.connectedMachine(t)
	asker := f.idleLead(t, machine)
	f.commands.disconnect(machine)

	wake := func(target reportLead, authorID, postID, text string) bool {
		t.Helper()
		var woken bool
		f.apply(t, target.machine, func(ctx context.Context, tx *store.Tx) error {
			var err error
			woken, err = f.service.WakeAgent(ctx, tx, target.machine, target.agent, authorID, postID, text)
			return err
		})
		return woken
	}
	waiting := func(agentID string) int64 {
		t.Helper()
		return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", agentID)
	}

	// A question of an agent and the owner's reply reach an agent whose machine is not connected.
	question, reply := recordsID(t), recordsID(t)
	if wake(asker, author.agent, question, "A question.") || wake(asker, "", reply, "The owner's reply.") {
		t.Fatal("An agent on a machine that is not connected was woken.")
	}
	if got := waiting(asker.agent); got != 2 {
		t.Fatalf("%d wakes wait for the agent on a machine that is not connected, want 2.", got)
	}

	// A stopped agent keeps its wake for a resume, as it keeps a notice.
	stopped := f.lead(t, f.connected, "stopped", false)
	if wake(stopped, "", recordsID(t), "A note.") || waiting(stopped.agent) != 1 {
		t.Fatal("The wake of a stopped agent did not wait for its resume.")
	}

	// An agent that the machine does not have is not woken, and nothing waits for it.
	if wake(reportLead{machine: machine, agent: recordsID(t)}, "", recordsID(t), "A note.") {
		t.Fatal("An agent that the machine does not have was woken.")
	}
	if got := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE machine_id = $1", machine); got != 2 {
		t.Fatalf("%d wakes wait on the machine, want only the two of its agent.", got)
	}

	// The machine connects, and the next sweep delivers both wakes in order with their posts.
	f.commands.connect(machine)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	if err := f.service.Sweep(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if got := waiting(asker.agent); got != 0 {
		t.Fatalf("%d wakes still wait after the machine connected, want 0.", got)
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items q JOIN thread_items r ON r.agent_id = q.agent_id
    WHERE q.agent_id = $1
        AND q.post_id = $2 AND q.origin = 'agent' AND q.origin_agent_id = $3 AND q.text = 'A question.'
        AND q.turn = q.number AND coalesce(q.delivery, 'sent') = 'sent'
        AND r.post_id = $4 AND r.origin = 'owner' AND r.text = 'The owner''s reply.'
        AND r.turn = q.turn AND r.number > q.number)`, asker.agent, question, author.agent, reply) {
		t.Fatal("The waiting wakes did not reach the agent in order, each with its post, the first beginning a turn that reads as sent until its receipt.")
	}
}
