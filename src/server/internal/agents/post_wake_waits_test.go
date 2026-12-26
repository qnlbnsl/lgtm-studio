package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The wake of a post follows survival's rules for messages (design of 2026-12-01 on teams, tasks
// and the build loop, part 1): a wake that its agent cannot receive now waits in the queue of
// notices, and the server delivers it, with its post's identifier, once the agent can receive it.
// An agent that the machine does not have is not woken, and nothing waits for it.
func TestWakeWaitsForTheAgent(t *testing.T) {
	t.Parallel()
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
			woken, err = f.service.enqueueWake(ctx, tx, target.machine, target.agent, authorID, postID, text)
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

func TestWakeHeldForUsageIsNotReportedAsSent(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	slot := holdAccount(t, f, lead)
	postID := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		sent, err := f.service.enqueueWake(ctx, tx, lead.machine, lead.agent, "", postID, "Please check the demo.")
		if sent {
			t.Fatal("The post reported a wake while the account was held.")
		}
		return err
	})
	if len(promptsOf(t, f, lead)) != 0 {
		t.Fatal("The held post sent a prompt.")
	}
	resetHold(t, f, lead, slot)
	sweepNow(t, f)
	if got := promptsOf(t, f, lead); len(got) != 1 || got[0].Text != "Please check the demo." {
		t.Fatalf("The post did not survive the hold: %v", got)
	}
}

func TestRefusedPostDispatchIsNotReportedAsSent(t *testing.T) {
	t.Parallel()
	f, lead, report, _ := idleRegistryTeamLead(t)
	policy := f.service.modelPolicy
	postID := recordsID(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE posts(id text PRIMARY KEY, project_id text)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO posts VALUES($1,$2)", postID, f.leadReport.project); err != nil {
			return err
		}
		binding, err := policy.Binding(ctx, tx, lead.ID)
		if err != nil {
			return err
		}
		out, err := policy.SaveWake(ctx, tx, postID, lead.ID, binding)
		if err != nil || out.GetValidation() == nil {
			t.Fatalf("Could not prepare the wake: %v, %v", out, err)
		}
		return nil
	})
	// The account is no longer eligible when the queue tries to send the post.
	storetest.Exec(t, f.observer, "UPDATE sign_ins SET enabled=false")
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		sent, err := f.service.enqueueWake(ctx, tx, f.connected, lead.ID, f.leadReport.agent, postID, "Check the demo.")
		if err != nil {
			return err
		}
		out, err := policy.StoredWake(ctx, tx, postID, lead.ID)
		if sent || out.GetRefusal() == 0 {
			t.Fatalf("The refused post reported sent=%t, outcome=%v", sent, out)
		}
		return err
	})
	if len(f.agentCommands(t, report, link.CommandPrompt)) != 0 || storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE post_id=$1", postID) != 0 {
		t.Fatal("A refused wake sent a command or stayed in the queue.")
	}
}

func TestWakeWaitsForVerification(t *testing.T) {
	for _, when := range []string{"queue", "notice", "dispatch", "disabled"} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			f, lead, report, _ := registryTeamLead(t, true)
			policy := f.service.modelPolicy
			b := board.New(f.db, f.registry, nil)
			f.service.WorkerBoard = b
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return b.WorkerEvent(ctx, tx, f.leadReport.agent, lead.ID, "", "test", "Check the demo.", linkv1.PostKind_POST_KIND_BLOCKED)
			})
			id := storetest.Scalar[string](t, f.observer, "SELECT id FROM posts WHERE event_key='test'")
			pause := func() { storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=8") }
			if when == "queue" {
				pause()
			}
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				b, err := policy.Binding(ctx, tx, lead.ID)
				if err != nil {
					return err
				}
				_, err = policy.SaveWake(ctx, tx, id, lead.ID, b)
				return err
			})
			if when == "notice" {
				pause()
			}
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				_, err := f.service.enqueueWake(ctx, tx, f.connected, lead.ID, f.leadReport.agent, id, "Check the demo.")
				return err
			})
			offset := 0
			if when == "dispatch" || when == "disabled" {
				cmd := f.agentCommands(t, report, link.CommandPrompt)[0]
				offset++
				if when == "disabled" {
					storetest.Exec(t, f.observer, "UPDATE sign_ins SET enabled=false")
				} else {
					pause()
				}
				f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
					ok, err := f.service.CheckCommandModel(ctx, tx, f.connected, cmd)
					if ok || err != nil {
						t.Fatalf("dispatch %t %v", ok, err)
					}
					return f.service.SettleCommand(ctx, tx, link.Settlement{MachineID: f.connected, Command: cmd, Outcome: link.OutcomeFailed})
				})
				if when == "disabled" {
					f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
						out, err := policy.StoredWake(ctx, tx, id, lead.ID)
						if err == nil && out.Refusal != webv1.ModelRejectionCode_MODEL_REJECTION_CODE_ACCOUNT_BLOCKED {
							t.Fatalf("Wrong final reason: %v", out)
						}
						return err
					})
					if got := storetest.Scalar[int32](t, f.observer, "SELECT undelivered_reason FROM thread_items WHERE post_id=$1", id); got != int32(undeliveredReplaced) {
						t.Fatalf("Server policy refusal blamed the machine (%d)", got)
					}
					return
				}
			}
			run := func() {
				f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
					if err := f.service.releaseUsageHolds(ctx, tx, f.connected); err != nil {
						return err
					}
					return f.service.sendWaitingNotices(ctx, tx, f.connected, lead.ID)
				})
			}
			run()
			if len(f.agentCommands(t, report, link.CommandPrompt)) != offset {
				t.Fatal("Sent an unverified post")
			}
			storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET session_revision=8,description_revision=8")
			run()
			run()
			got := f.agentCommands(t, report, link.CommandPrompt)
			if len(got) != offset+1 || got[offset].GetPrompt().GetStartId() != lead.StartID || got[offset].GetPrompt().GetText() != "Check the demo." {
				t.Fatalf("Lost or repeated the verified wake: %v", got)
			}
		})
	}
}
