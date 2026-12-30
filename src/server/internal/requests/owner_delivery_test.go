package requests

import (
	"context"
	"errors"
	"os"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestAskOwnerWakesIdleLeadAfterCredentialRefresh(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		workflow.Migrations(), agents.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations(), store.Migrations{Part: "signins", Files: os.DirFS("../signins/migrations")}); err != nil {
		t.Fatal(err)
	}
	lead := f.agent(t, "", levelAsk)
	account := newID(t)
	revision := uint64(1)
	policy := modelpolicy.New(modelpolicy.Options{Store: f.db, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{
			MachineID: f.machine, SignInID: account, CredentialRevision: revision, Harness: "claude", RunMode: "interactive",
			EligibleMachine: true, SignedIn: true, Authorized: true,
			Models: []md.AdvertisedModel{{ModelID: "claude-opus-5-5", Canonical: "claude-opus-5-5", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}},
		}}}, nil
	}})
	service := agents.NewService(f.db, nil, f.registry, f.commands, nil, nil, t.Context())
	service.SetModelPolicy(policy)
	service.RegisterRequestHooks(agents.RequestHooks{TurnEnded: f.service.TurnEnded})
	f.service.SetAgentMessages(service.SendOwnerAnswer)
	var observed *webv1.ModelObservedSelection
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		r, err := policy.ResolveInTx(ctx, tx, modelpolicy.ResolveRequest{
			Request:  md.Request{ProjectID: f.project, Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "interactive"},
			LaunchID: lead.start, AssignmentID: lead.id,
		})
		if err != nil {
			return err
		}
		if err = policy.BindAssignment(ctx, tx, lead.id, lead.start, r); err != nil {
			return err
		}
		observed = &webv1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement}
		_, err = tx.Exec(ctx, `UPDATE agents SET model_id=$2, effort_id=$3, sign_in_id=$4, sign_in_revision=1, start_mode=2, run_mode=2 WHERE id=$1`,
			lead.id, r.Selection.ModelId, r.Selection.EffortId, account)
		return err
	})
	id, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: "Which cache?"})
	if err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return service.ApplyTurnEnded(ctx, tx, f.machine, &linkv1.TurnEnded{AgentId: lead.id, StartId: lead.start, RunId: lead.run, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: observed})
	})
	f.requireOpen(t, id)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		binding, err := policy.Binding(ctx, tx, lead.id)
		if err != nil {
			return err
		}
		if _, err = policy.ValidateContinuation(ctx, tx, binding); err != nil {
			return err
		}
		revision++
		if _, err = policy.ValidateContinuation(ctx, tx, binding); !errors.Is(err, modelpolicy.ErrAssignment) {
			t.Fatalf("A continuation with stale credentials returned %v.", err)
		}
		return service.SendNotice(ctx, tx, f.machine, lead.id, lead.id, "An ordinary notice.")
	})
	msg := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{
		Answers: []*webv1.QuestionAnswer{{Text: proto.String("Use SQLite.")}},
	}}}
	f.answer(t, "answer", id, msg)
	f.answer(t, "answer", id, msg)
	f.requireRefused(t, id, msg, errNotWaiting)
	if f.commands.count() != 1 {
		t.Fatalf("Expected one owner prompt, got %d commands.", f.commands.count())
	}
	command := f.commands.commands[0]
	prompt := command.GetPrompt()
	if prompt.GetAgentId() != lead.id || prompt.GetStartId() != lead.start || prompt.GetText() != `The owner answered "Which cache?": Use SQLite.` {
		t.Fatalf("Unexpected prompt after the credential refresh: %v", command)
	}
	if !storetest.Scalar[bool](t, f.observer, `SELECT EXISTS (SELECT FROM agents a JOIN thread_items t ON t.agent_id=a.id
        WHERE a.id=$1 AND t.answered_request_id=$2 AND t.origin='owner' AND t.origin_agent_id IS NULL AND t.delivery='sent'
        AND a.state='working' AND t.turn=t.number AND t.turn=a.active_turn AND t.turn=$3)`, lead.id, id, prompt.Turn) {
		t.Fatal("The owner answer did not open its own turn.")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		ok, err := service.CheckCommandModel(ctx, tx, f.machine, command)
		if err != nil {
			return err
		}
		if !ok {
			t.Fatal("The outbox refused the owner's answer.")
		}
		return service.ApplyMessageDelivered(ctx, tx, f.machine, &linkv1.MessageDelivered{AgentId: lead.id, StartId: lead.start, RunId: lead.run,
			Item: prompt.Turn, Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN})
	})
	if got := storetest.Scalar[string](t, f.observer, "SELECT delivery FROM thread_items WHERE answered_request_id=$1", id); got != "began_turn" {
		t.Fatalf("The answer's delivery is %q.", got)
	}
}

func TestAskOwnerOfflineAnswerSurvivesRestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	worker := f.agent(t, lead.id, levelAsk)
	service := agents.NewService(f.db, nil, f.registry, f.commands, nil, nil, t.Context())
	id, err := f.askOwner(t, worker, &linkv1.AskOwnerRequest{Question: "Go on?", Recommendation: proto.String("Proceed.")})
	if err != nil {
		t.Fatal(err)
	}
	msg := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}
	f.requireRefused(t, id, msg, errInternal)
	f.requireOpen(t, id)
	f.commands.setHeld(f.machine, false)
	// A failure after queueing rolls back both the reply and the request closure.
	f.service.SetAgentMessages(func(ctx context.Context, tx *store.Tx, machineID, agentID, requestID, text string) error {
		if err := service.SendOwnerAnswer(ctx, tx, machineID, agentID, requestID, text); err != nil {
			return err
		}
		return errInternal
	})
	f.requireRefused(t, id, msg, errInternal)
	f.requireOpen(t, id)
	f.service.SetAgentMessages(service.SendOwnerAnswer)
	f.answer(t, "offline", id, msg)
	f.answer(t, "offline", id, msg)
	if f.commands.count() != 0 || storetest.Scalar[int](t, f.observer, `SELECT count(*) FROM agent_waiting_notices
        WHERE lead_id=$1 AND origin='owner' AND worker_id IS NULL AND answered_request_id=$2`, worker.id, id) != 1 {
		t.Fatal("The offline answer did not wait exactly once for the asking worker.")
	}

	// The runner has resumed the worker on a new start. The server can also
	// restart without remembering the pending answer in memory.
	worker.start, worker.run = newID(t), newID(t)
	storetest.Exec(t, f.observer, "UPDATE agents SET start_id=$2,run_id=$3 WHERE id=$1", worker.id, worker.start, worker.run)
	service = agents.NewService(f.db, nil, f.registry, f.commands, nil, nil, t.Context())
	f.commands.setHeld(f.machine, true)
	for range 2 {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return service.StreamAdmitted(ctx, tx, link.Admission{MachineID: f.machine, Ready: true})
		})
	}
	if f.commands.count() != 1 {
		t.Fatalf("Expected one steer, got %d commands.", f.commands.count())
	}
	steer := f.commands.commands[0].GetSteer()
	if steer.GetAgentId() != worker.id || steer.GetStartId() != worker.start || steer.GetTurn() != 1 || !steer.GetSteerOnly() ||
		steer.GetText() != `The owner accepted your recommendation for "Go on?": Proceed.` {
		t.Fatalf("Unexpected steer on reconnect: %v", steer)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return service.ApplyMessageDelivered(ctx, tx, f.machine, &linkv1.MessageDelivered{AgentId: worker.id, StartId: worker.start, RunId: worker.run,
			Item: steer.Item, Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED})
	})
	if !storetest.Scalar[bool](t, f.observer, `SELECT EXISTS (SELECT FROM thread_items WHERE agent_id=$1 AND answered_request_id=$2
        AND origin='owner' AND delivery='steered' AND number=$3) AND NOT EXISTS (SELECT FROM agent_waiting_notices)
        AND NOT EXISTS (SELECT FROM agent_waiting_messages)`, worker.id, id, steer.Item) {
		t.Fatal("The resumed worker did not settle the owner's answer.")
	}
}

func TestAskOwnerReceiptSurvivesLateReports(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"repository", "work"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			lead := f.agent(t, "", levelAsk)
			storetest.Exec(t, f.observer, `
UPDATE projects SET kind = $2, branch = CASE WHEN $2 = 'work' THEN 'feature' END,
    merge_target = CASE WHEN $2 = 'work' THEN 'main' END WHERE id = $1`, f.project, kind)
			storetest.Exec(t, f.observer, "UPDATE agents SET start_mode = 2, run_mode = 2 WHERE id = $1", lead.id)
			service := agents.NewService(f.db, nil, f.registry, f.commands, nil, nil, t.Context())
			f.service.SetAgentMessages(service.SendOwnerAnswer)
			service.RegisterRequestHooks(agents.RequestHooks{TurnEnded: f.service.TurnEnded})
			id, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: "Which cache?"})
			if err != nil {
				t.Fatal(err)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return service.ApplyTurnEnded(ctx, tx, f.machine, &linkv1.TurnEnded{AgentId: lead.id, StartId: lead.start, RunId: lead.run,
					Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED})
			})
			msg := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{
				Answers: []*webv1.QuestionAnswer{{Text: proto.String("SQLite")}},
			}}}
			f.answer(t, "answer", id, msg)
			if f.commands.count() != 1 || f.commands.commands[0].GetPrompt().GetAgentId() != lead.id {
				t.Fatal("The idle conversation did not receive exactly one prompt.")
			}
			item := f.commands.commands[0].GetPrompt().Turn
			receipt := func(outcome linkv1.MessageDeliveryOutcome) {
				t.Helper()
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					return service.ApplyMessageDelivered(ctx, tx, f.machine, &linkv1.MessageDelivered{
						AgentId: lead.id, StartId: lead.start, RunId: lead.run, Item: item, Outcome: outcome})
				})
			}
			receipt(linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
			revision := storetest.Scalar[int64](t, f.observer, "SELECT thread_revision FROM agents WHERE id = $1", lead.id)
			f.answer(t, "answer", id, msg)
			receipt(linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return service.ApplyThreadOutput(ctx, tx, f.machine, &linkv1.ThreadOutput{
					AgentId: lead.id, StartId: lead.start, RunId: lead.run, ItemId: newID(t), TerminalTurnId: proto.String(newID(t)),
					Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "A conflicting terminal prompt."}})
			})
			if f.commands.count() != 1 || !storetest.Scalar[bool](t, f.observer, `
SELECT a.active_turn = $2 AND a.thread_revision = $3 AND t.delivery = 'began_turn' AND t.answered_request_id = $4
    AND NOT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = a.id)
FROM agents a JOIN thread_items t ON t.agent_id = a.id AND t.number = $2 WHERE a.id = $1`, lead.id, item, revision, id) {
				t.Fatal("A replay displaced or retried an acknowledged answer.")
			}
		})
	}
}

func TestAskOwnerFollowsResumedConversation(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"machine_restarted", "runner_updated", "paused"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			lead := f.agent(t, "", levelAsk)
			service := agents.NewService(f.db, nil, f.registry, f.commands, nil, nil, t.Context())
			f.service.SetAgentMessages(service.SendOwnerAnswer)
			ask := func(text string) string {
				t.Helper()
				id, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: text, Recommendation: proto.String("Proceed.")})
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			first, second := ask("Go on?"), ask("Run the tests?")
			native := f.ask(t, lead, 1, &linkv1.RequestAsked_Question{Question: &linkv1.QuestionAsked{
				Questions: []*linkv1.Question{{Text: "Which cache?"}},
			}})
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return f.service.StartEnded(ctx, tx, lead.id, lead.start, reason)
			})
			f.requireClosed(t, native, webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED)
			f.requireOpen(t, first)
			f.requireOpen(t, second)
			// The saved session resumed idle. The original card still names its
			// asking turn, while the answer must reach only the new start.
			lead.start, lead.run = newID(t), newID(t)
			storetest.Exec(t, f.observer, "UPDATE agents SET start_id=$2, run_id=$3, active_turn=NULL, state='idle' WHERE id=$1",
				lead.id, lead.start, lead.run)
			accept := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}
			f.answer(t, "resume", first, accept)
			f.answer(t, "resume", first, accept)
			if f.commands.count() != 1 || f.commands.commands[0].GetPrompt().GetStartId() != lead.start {
				t.Fatal("The answer did not reach the resumed start exactly once.")
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return f.service.StartEnded(ctx, tx, lead.id, lead.start, "")
			})
			f.requireClosed(t, second, webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED)
			f.requireRefused(t, second, accept, errNotWaiting)
		})
	}
}

func TestAskOwnerSurvivesModeChangeAfterRestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	service := agents.NewService(f.db, nil, f.registry, f.commands, nil, nil, t.Context())
	f.service.SetAgentMessages(service.SendOwnerAnswer)
	ask := func(question string) string {
		t.Helper()
		id, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: question, Recommendation: proto.String("Proceed.")})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	end := func(reason string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.StartEnded(ctx, tx, lead.id, lead.start, reason)
		})
	}

	earlier := ask("Continue?")
	end("machine_restarted")
	f.requireOpen(t, earlier)
	lead.start, lead.run = newID(t), newID(t)
	storetest.Exec(t, f.observer, "UPDATE agents SET start_id=$2, run_id=$3 WHERE id=$1", lead.id, lead.start, lead.run)
	current := ask("Run the checks?")
	native := f.ask(t, lead, 1, &linkv1.RequestAsked_Question{Question: &linkv1.QuestionAsked{
		Questions: []*linkv1.Question{{Text: "Which folder?"}},
	}})
	var permission string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		permission, err = f.service.AskPersonalFile(ctx, tx, f.machine, lead.id, "notes/private.md")
		return err
	})
	end(agents.StartEndedForModeChange)
	f.requireOpen(t, earlier)
	f.requireOpen(t, current)
	f.requireClosed(t, native, webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED)
	f.requireClosed(t, permission, webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED)

	lead.start = newID(t)
	storetest.Exec(t, f.observer, "UPDATE agents SET start_id=$2, state='idle', active_turn=NULL WHERE id=$1", lead.id, lead.start)
	accept := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}
	f.answer(t, "after-change", earlier, accept)
	f.answer(t, "after-change", earlier, accept)
	if f.commands.count() != 1 || f.commands.commands[0].GetPrompt().GetStartId() != lead.start {
		t.Fatal("The earlier answer did not reach the replacement start exactly once.")
	}
	end("")
	f.requireClosed(t, current, webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED)
	f.requireRefused(t, current, accept, errNotWaiting)
}

func (*commandsDouble) ReplaceCommand(context.Context, *store.Tx, string, string, bool) error {
	return nil
}
