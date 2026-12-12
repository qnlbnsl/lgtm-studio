package requests

import (
	"context"
	"errors"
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
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestAskOwnerWakesIdleLeadAfterCredentialRefresh(t *testing.T) {
	f := newFixture(t)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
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

	// The client has resumed the worker on a new start. The server can also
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
