package agents

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	actionMessage        = "  Keep this message exactly.\n\tContinue with café and 🌱.  "
	actionInvalidID      = "The identifier, turn, or agent choice is invalid."
	actionInvalidText    = "The goal or message is invalid."
	actionInvalidKey     = "The request key is invalid."
	actionKeyConflict    = "That request key was already used for a different request."
	actionNoSession      = "Sign in to continue."
	actionNoAgent        = "The agent was not found."
	actionNoMachine      = "The machine was not found."
	actionNoTurn         = "The turn was not found."
	actionOffline        = "The machine is not connected."
	actionEnded          = "The agent has ended."
	actionStopping       = "The agent is stopping."
	actionStarting       = "The agent is starting."
	actionMaxTextBytes   = 32768
	actionMaxKeyBytes    = 256
	actionCommandTTLText = "2 minutes"
)

func TestAgentSendReceiptAndPrecedence(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	machine := f.connected
	lead := f.idleLead(t, machine)

	t.Run("RequestShapeBeforeAnyWrite", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		before := f.observe(t, lead)
		valid := &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}
		for _, keys := range [][]string{nil, {""}, {actionKey(t), actionKey(t)}, {strings.Repeat("k", actionMaxKeyBytes+1)}} {
			_, err := callAction(t, f, f.client.SendMessage, valid, keys...)
			requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidKey)
		}
		for _, id := range []string{"", strings.ToUpper(lead.agent), wrongVersionID(lead.agent), lead.agent + "0"} {
			_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: id, Text: actionMessage}, actionKey(t))
			requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidID)
		}
		for _, text := range []string{"", " \n\t ", "before\x00after", strings.Repeat("a", actionMaxTextBytes+1)} {
			_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: text}, actionKey(t))
			requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidText)
		}
		_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: recordsID(t), Text: actionMessage}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeNotFound, actionNoAgent)
		_, err = callActionAs(t, "", f.client.SendMessage, valid, actionKey(t))
		requireActionRefusal(t, err, connect.CodeUnauthenticated, actionNoSession)
		_, err = f.service.SendMessage(t.Context(), directActionRequest(valid, actionKey(t)))
		requireActionRefusal(t, err, connect.CodeUnauthenticated, actionNoSession)
		f.requireNoAction(t, lead, before)
	})

	key := actionKey(t)
	t.Run("OneTurnAndCommand", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		before := f.observe(t, lead)
		head := recordsFeedHead(t, f.observer)
		reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, key)
		requireActionReply(t, err)
		if reply.GetTurn() != 2 {
			t.Fatalf("SendMessage replied with turn %d, want the new user item 2.", reply.GetTurn())
		}
		f.requireLead(t, lead, "working", lead.run, 2, "", false, true, 2)
		f.requireLastTurn(t, lead, 2)
		f.requireGoal(t, lead)
		f.requireUserItem(t, lead, 2, 2, actionMessage)
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != 1 || !proto.Equal(prompts[0].GetPrompt(), &linkv1.Prompt{
			AgentId: lead.agent, StartId: lead.start, Turn: 2, Text: actionMessage,
		}) {
			t.Errorf("SendMessage queued %d prompts, want one with the exact agent, start, turn and bytes.", len(prompts))
		}
		if got := f.observe(t, lead); got.receipts != before.receipts+1 || got.intents != before.intents {
			t.Error("SendMessage did not save exactly one receipt, or it changed a stop intent.")
		}
		f.requireAgentReferences(t, head, "agents//"+lead.agent, "agent_thread/"+lead.agent+"/2/2")
	})

	t.Run("ReplayAcrossEncodingsAndUnknownFields", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		before := f.observe(t, lead)
		reply, err := callAction(t, f, f.jsonClient.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, key)
		requireActionReply(t, err)
		if reply.GetTurn() != 2 {
			t.Errorf("The JSON replay returned turn %d, want the saved turn 2.", reply.GetTurn())
		}
		extended := &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}
		extended.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 99, protowire.VarintType), 7))
		reply, err = callAction(t, f, f.client.SendMessage, extended, key)
		requireActionReply(t, err)
		if reply.GetTurn() != 2 {
			t.Errorf("A replay with an unknown field returned turn %d, want the saved turn 2.", reply.GetTurn())
		}
		f.requireNoAction(t, lead, before)
	})

	t.Run("ReplayOfflineAfterTurnCompletion", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.commands.disconnect(machine)
		defer f.commands.connect(machine)
		before := f.observe(t, lead)
		reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, key)
		requireActionReply(t, err)
		if reply.GetTurn() != 2 {
			t.Errorf("The offline replay returned turn %d, want the saved turn 2.", reply.GetTurn())
		}
		_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeUnavailable, actionOffline)
		f.requireNoAction(t, lead, before)
	})

	t.Run("KeyConflictAcrossBodyAndProcedure", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		before := f.observe(t, lead)
		_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage + "."}, key)
		requireActionRefusal(t, err, connect.CodeAlreadyExists, actionKeyConflict)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 2}, key)
		requireActionRefusal(t, err, connect.CodeAlreadyExists, actionKeyConflict)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, key)
		requireActionRefusal(t, err, connect.CodeAlreadyExists, actionKeyConflict)
		f.requireNoAction(t, lead, before)
	})

	t.Run("QueueRollback", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		retry := actionKey(t)
		before := f.observe(t, lead)
		head := recordsFeedHead(t, f.observer)
		f.commands.fail.Store(true)
		_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, retry)
		f.commands.fail.Store(false)
		if err == nil {
			t.Fatal("A refused prompt enqueue did not abort SendMessage.")
		}
		if strings.Contains(err.Error(), errActionQueueFault.Error()) {
			t.Error("SendMessage exposed the internal enqueue failure instead of a fixed error.")
		}
		f.requireNoAction(t, lead, before)
		if recordsFeedHead(t, f.observer) != head {
			t.Error("The rolled-back SendMessage published a feed reference.")
		}
		reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, retry)
		requireActionReply(t, err)
		if reply.GetTurn() != 3 {
			t.Errorf("The retried key returned turn %d, want the fresh turn 3.", reply.GetTurn())
		}
		f.requireLead(t, lead, "working", lead.run, 3, "", false, true, 3)
		f.requireUserItem(t, lead, 3, 3, actionMessage)
		if prompts := f.agentCommands(t, lead, link.CommandPrompt); len(prompts) != 2 {
			t.Errorf("The lead has %d unsettled prompts after rollback and retry, want two.", len(prompts))
		}
		f.turnEnd(t, lead, lead.run, 3, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})

	t.Run("ExactTextLimit", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		limited := f.idleLead(t, machine)
		// 16,383 two-byte characters and two single-byte characters fill the limit exactly.
		text := strings.Repeat("é", (actionMaxTextBytes-2)/2) + "ab"
		if len(text) != actionMaxTextBytes {
			t.Fatal("The fixture text does not have the exact byte limit.")
		}
		reply, err := callAction(t, f, f.jsonClient.SendMessage, &webv1.SendMessageRequest{AgentId: limited.agent, Text: text}, actionKey(t))
		requireActionReply(t, err)
		if reply.GetTurn() != 2 {
			t.Errorf("The exact-limit message returned turn %d, want 2.", reply.GetTurn())
		}
		f.requireUserItem(t, limited, 2, 2, text)
		prompts := f.agentCommands(t, limited, link.CommandPrompt)
		if len(prompts) != 1 || prompts[0].GetPrompt().GetText() != text {
			t.Error("The exact-limit prompt does not carry the stored bytes.")
		}
	})

	t.Run("StateCollisions", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		final := f.lead(t, machine, "failed", true)
		stopping := f.lead(t, machine, "working", true)
		f.intent(t, stopping, false, true)
		starting := f.lead(t, machine, "starting", true)
		offline := f.lead(t, f.machine(t), "working", true)
		for _, tc := range []struct {
			name     string
			lead     reportLead
			code     connect.Code
			sentence string
		}{
			{"Final", final, connect.CodeFailedPrecondition, actionEnded},
			{"StoppingBeforeActive", stopping, connect.CodeFailedPrecondition, actionStopping},
			{"Starting", starting, connect.CodeFailedPrecondition, actionStarting},
			{"OfflineBeforeActive", offline, connect.CodeUnavailable, actionOffline},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share the agent fixture and its state.
				before := f.observe(t, tc.lead)
				_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: tc.lead.agent, Text: actionMessage}, actionKey(t))
				requireActionRefusal(t, err, tc.code, tc.sentence)
				f.requireNoAction(t, tc.lead, before)
			})
		}
	})

	t.Run("RemovedMachine", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		removed := f.connectedMachine(t)
		historical := f.idleLead(t, removed)
		saved := actionKey(t)
		reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: historical.agent, Text: actionMessage}, saved)
		requireActionReply(t, err)
		f.turnEnd(t, historical, historical.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.removeMachine(t, removed)
		before := f.observe(t, historical)
		replayed, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: historical.agent, Text: actionMessage}, saved)
		requireActionReply(t, err)
		if replayed.GetTurn() != reply.GetTurn() {
			t.Error("The replay after machine removal did not return the saved turn.")
		}
		_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: historical.agent, Text: actionMessage}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeNotFound, actionNoMachine)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: historical.agent, Turn: 2}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeNotFound, actionNoMachine)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: historical.agent}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeFailedPrecondition, actionEnded)
		f.requireNoAction(t, historical, before)
	})
}

func TestAgentCancelExactTurn(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	machine := f.connected

	t.Run("ActiveTurn", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.lead(t, machine, "working", true)
		before := f.observe(t, lead)
		head := recordsFeedHead(t, f.observer)
		key := actionKey(t)
		_, err := callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}, key)
		requireActionReply(t, err)
		f.requireCancels(t, lead, 1)
		if f.snapshot(t, lead).rows != before.lead.rows {
			t.Error("Queuing a cancellation changed the lead or its thread before a terminal report.")
		}
		f.requireAgentReferences(t, head)
		if got := f.observe(t, lead); got.receipts != before.receipts+1 {
			t.Error("CancelReply did not save one receipt.")
		}
		replayBefore := f.observe(t, lead)
		_, err = callAction(t, f, f.jsonClient.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}, key)
		requireActionReply(t, err)
		f.requireNoAction(t, lead, replayBefore)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 2}, key)
		requireActionRefusal(t, err, connect.CodeAlreadyExists, actionKeyConflict)
		f.requireNoAction(t, lead, replayBefore)
	})

	t.Run("StartingGoalIsInactive", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.lead(t, machine, "starting", true)
		before := f.observe(t, lead)
		key := actionKey(t)
		_, err := callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}, key)
		requireActionReply(t, err)
		f.requireCancels(t, lead)
		after := f.observe(t, lead)
		if after.lead != before.lead || after.commands != before.commands || after.receipts != before.receipts+1 {
			t.Error("Cancelling the saved goal while starting was not an empty replayable no-op.")
		}

		run := recordsID(t)
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, machine, lead.started(run))
		})
		lead.run = run
		f.requireLead(t, lead, "working", run, 1, "", false, true, 1)
		replayBefore := f.observe(t, lead)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}, key)
		requireActionReply(t, err)
		f.requireNoAction(t, lead, replayBefore)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}, actionKey(t))
		requireActionReply(t, err)
		f.requireCancels(t, lead, 1)
	})

	t.Run("EndedFinalAndSupersededTurns", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		ended := f.idleLead(t, machine)
		final := f.lead(t, machine, "failed", true)
		superseded := f.lead(t, machine, "working", true)
		settlementLaterTurnDouble(t, f.leadReportsFixture, superseded, superseded.run, 2)
		for _, lead := range []reportLead{ended, final, superseded} {
			before := f.observe(t, lead)
			_, err := callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}, actionKey(t))
			requireActionReply(t, err)
			f.requireCancels(t, lead)
			after := f.observe(t, lead)
			if after.lead.rows != before.lead.rows || after.receipts != before.receipts+1 {
				t.Error("A known ended or superseded turn did not give an empty receipt without changing the lead.")
			}
		}
		// The successor turn is still active and is cancelled only when it is named.
		f.requireLead(t, superseded, "working", superseded.run, 2, "", false, true, 2)
		_, err := callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: superseded.agent, Turn: 2}, actionKey(t))
		requireActionReply(t, err)
		f.requireCancels(t, superseded, 2)
	})

	t.Run("TurnsThatNeverOpened", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.lead(t, machine, "working", true)
		// The cancelled turn adds a note at item 2. That number never opened a turn.
		f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED)
		before := f.observe(t, lead)
		for _, turn := range []uint64{2, 3, 1 << 40, math.MaxInt64 + 1, math.MaxUint64} {
			_, err := callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: turn}, actionKey(t))
			requireActionRefusal(t, err, connect.CodeNotFound, actionNoTurn)
		}
		_, err := callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 0}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidID)
		f.requireNoAction(t, lead, before)
	})

	t.Run("LaterHeldPrompt", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.idleLead(t, machine)
		reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, actionKey(t))
		requireActionReply(t, err)
		if reply.GetTurn() != 2 {
			t.Fatalf("The follow-up opened turn %d, want 2.", reply.GetTurn())
		}
		before := f.snapshot(t, lead)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 2}, actionKey(t))
		requireActionReply(t, err)
		f.requireCancels(t, lead, 2)
		if len(f.agentCommands(t, lead, link.CommandPrompt)) != 1 {
			t.Error("Cancelling the held prompt changed its queued command.")
		}
		if f.snapshot(t, lead).rows != before.rows {
			t.Error("Cancelling the held prompt changed the lead before a terminal report.")
		}
	})

	t.Run("ConnectionBeforeTurnAge", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		active := f.lead(t, machine, "working", true)
		ended := f.idleLead(t, machine)
		f.commands.disconnect(machine)
		defer f.commands.connect(machine)
		for _, lead := range []reportLead{active, ended} {
			before := f.observe(t, lead)
			_, err := callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}, actionKey(t))
			requireActionRefusal(t, err, connect.CodeUnavailable, actionOffline)
			f.requireNoAction(t, lead, before)
		}
	})

	t.Run("RequestShape", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.lead(t, machine, "working", true)
		before := f.observe(t, lead)
		valid := &webv1.CancelReplyRequest{AgentId: lead.agent, Turn: 1}
		_, err := callAction(t, f, f.client.CancelReply, valid)
		requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidKey)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: wrongVersionID(lead.agent), Turn: 1}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidID)
		_, err = callAction(t, f, f.client.CancelReply, &webv1.CancelReplyRequest{AgentId: recordsID(t), Turn: 1}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeNotFound, actionNoAgent)
		_, err = callActionAs(t, "", f.client.CancelReply, valid, actionKey(t))
		requireActionRefusal(t, err, connect.CodeUnauthenticated, actionNoSession)
		_, err = f.service.CancelReply(t.Context(), directActionRequest(valid, actionKey(t)))
		requireActionRefusal(t, err, connect.CodeUnauthenticated, actionNoSession)
		f.requireNoAction(t, lead, before)
	})
}

func TestAgentStopIntentReceipt(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)

	t.Run("OfflineRepeatAndAutomaticCleanup", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		machine := f.connectedMachine(t)
		lead := f.lead(t, machine, "working", true)
		f.commands.disconnect(machine)
		before := f.observe(t, lead)
		head := recordsFeedHead(t, f.observer)
		first := actionKey(t)
		_, err := callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, first)
		requireActionReply(t, err)
		intent := f.ownerIntent(t, lead)
		f.requireIntent(t, intent, true)
		f.requireStops(t, lead, 0)
		f.requireAgentReferences(t, head, "agents//"+lead.agent)
		f.requireLead(t, lead, "working", lead.run, 1, "", false, true, 1)
		if got := f.observe(t, lead); got.receipts != before.receipts+1 {
			t.Error("The offline stop did not save one receipt.")
		}

		awaitLaterActionTime(t, f, intent.at)
		repeat := f.observe(t, lead)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, first)
		requireActionReply(t, err)
		if got := f.observe(t, lead); got.receipts != repeat.receipts {
			t.Error("Replaying the stop key saved another receipt.")
		}
		second := actionKey(t)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, second)
		requireActionReply(t, err)
		f.requireIntent(t, intent, true)
		f.requireStops(t, lead, 0)
		if got := f.observe(t, lead); got.receipts != repeat.receipts+1 || got.intents != repeat.intents {
			t.Error("A second offline stop did not keep one intent with its own empty receipt.")
		}

		// A restart of the runner fails nothing by itself. Its inventory, which does not report the
		// lead's start, fails the lead and reuses the owner's intent for cleanup.
		f.commands.connect(machine)
		run := recordsID(t)
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			if err := f.service.RunChanged(ctx, tx, link.RunChange{MachineID: machine, PreviousRunID: lead.run, RunID: run, FirstEventNumber: 1}); err != nil {
				return err
			}
			return f.service.AgentStartsApplied(ctx, tx, machine, &linkv1.AgentStarts{})
		})
		f.requireLead(t, lead, "failed", lead.run, 0, "process_not_reported", false, true, 2)
		intent.command = proto.String(f.requireStops(t, lead, 1)[0])
		f.requireIntent(t, intent, true)

		finalBefore := f.observe(t, lead)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeFailedPrecondition, actionEnded)
		f.requireNoAction(t, lead, finalBefore)

		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, machine, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		f.requireIntent(t, intent, false)
		f.requireCheckout(t, lead, false, nil)
		released := f.observe(t, lead)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeFailedPrecondition, actionEnded)
		for _, key := range []string{first, second} {
			_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, key)
			requireActionReply(t, err)
		}
		f.requireNoAction(t, lead, released)
	})

	t.Run("OnlineOneAttemptPerIntent", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		machine := f.connectedMachine(t)
		lead := f.lead(t, machine, "working", true)
		starting := f.lead(t, machine, "starting", true)
		first := actionKey(t)
		_, err := callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, first)
		requireActionReply(t, err)
		intent := f.ownerIntent(t, lead)
		intent.command = proto.String(f.requireStops(t, lead, 1)[0])
		f.requireIntent(t, intent, true)

		awaitLaterActionTime(t, f, intent.at)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, actionKey(t))
		requireActionReply(t, err)
		if got := f.requireStops(t, lead, 1); got[0] != *intent.command {
			t.Error("A repeated stop replaced the outstanding attempt.")
		}
		f.requireIntent(t, intent, true)

		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: starting.agent}, actionKey(t))
		requireActionReply(t, err)
		startingIntent := f.ownerIntent(t, starting)
		startingIntent.command = proto.String(f.requireStops(t, starting, 1)[0])
		f.requireIntent(t, startingIntent, true)
		f.requireLead(t, starting, "starting", "", 0, "", false, true, 1)

		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		f.requireLead(t, lead, "stopped", lead.run, 0, "", false, false, 2)
		f.requireIntent(t, intent, false)
		released := f.observe(t, lead)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeFailedPrecondition, actionEnded)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, first)
		requireActionReply(t, err)
		f.requireNoAction(t, lead, released)
	})

	t.Run("RequestShape", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.lead(t, f.connected, "working", true)
		before := f.observe(t, lead)
		valid := &webv1.StopAgentRequest{AgentId: lead.agent}
		_, err := callAction(t, f, f.client.StopAgent, valid, "", actionKey(t))
		requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidKey)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: strings.ToUpper(lead.agent)}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeInvalidArgument, actionInvalidID)
		_, err = callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: recordsID(t)}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeNotFound, actionNoAgent)
		_, err = callActionAs(t, "", f.client.StopAgent, valid, actionKey(t))
		requireActionRefusal(t, err, connect.CodeUnauthenticated, actionNoSession)
		_, err = f.service.StopAgent(t.Context(), directActionRequest(valid, actionKey(t)))
		requireActionRefusal(t, err, connect.CodeUnauthenticated, actionNoSession)
		f.requireNoAction(t, lead, before)
	})
}

// TestAgentActionGuards gives two guards of the agent actions a case of their own (issue 1773).
func TestAgentActionGuards(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)

	t.Run("HeldMachineNotApproved", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		var waiting machines.Machine
		requireRecordsWrite(t, f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			waiting, err = f.registry.CreateWaiting(ctx, tx, machines.NewMachine{
				PublicKey: make([]byte, 32), HostName: "Waiting scripted machine", TokenID: recordsID(t),
			})
			return err
		}), "The unapproved fixture machine could not be created.")
		stream := recordsID(t)
		_, err := f.commands.BecomeCurrent(t.Context(), waiting.ID, stream, "127.0.0.1", link.RunAnnouncement{ID: recordsID(t), FirstEventNumber: 1})
		requireRecordsWrite(t, err, "Link could not admit the unapproved scripted stream.")
		f.commands.mu.Lock()
		f.commands.streams[waiting.ID] = stream
		f.commands.mu.Unlock()
		f.commands.connect(waiting.ID)

		lead := f.idleLead(t, waiting.ID)
		before := f.observe(t, lead)
		_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage}, actionKey(t))
		requireActionRefusal(t, err, connect.CodeUnavailable, actionOffline)
		f.requireNoAction(t, lead, before)
	})

	t.Run("StopOfIntentWithCommand", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.lead(t, f.connected, "working", true)
		// An automatic stop has queued its attempt before the owner's stop.
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			if err := f.service.putStopIntent(ctx, tx, lead.machine, lead.agent, lead.start, false, nil, time.Now()); err != nil {
				return err
			}
			return f.service.queueStopAttempt(ctx, tx, lead.machine, stopTarget{AgentID: lead.agent, StartID: lead.start})
		})
		queued := f.requireStops(t, lead, 1)[0]

		_, err := callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: lead.agent}, actionKey(t))
		requireActionReply(t, err)
		intent := f.ownerIntent(t, lead)
		intent.command = &queued
		f.requireIntent(t, intent, true)
		if got := f.requireStops(t, lead, 1); got[0] != queued {
			t.Error("The owner's stop replaced the outstanding attempt of the automatic stop.")
		}
	})
}

var errActionQueueFault = errors.New("The scripted command queue refused the action.")

// actionCommandsDouble stores real Link commands and stands in for the hub's held presence.
type actionCommandsDouble struct {
	*link.State
	mu      sync.Mutex
	streams map[string]string
	held    map[string]bool
	fail    atomic.Bool
}

func (d *actionCommandsDouble) EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if d.fail.Load() {
		return "", errActionQueueFault
	}
	return d.State.EnqueueCommand(ctx, tx, machineID, command, ttl)
}

func (d *actionCommandsDouble) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	found := make(map[string]machines.Presence)
	for _, id := range ids {
		if stream := d.streams[id]; stream != "" {
			found[id] = machines.Presence{StreamID: stream, Held: d.held[id], FactsReceived: true, HarnessesReceived: true}
		}
	}
	return found, nil
}

func (d *actionCommandsDouble) connect(machine string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held[machine] = d.streams[machine] != ""
}

func (d *actionCommandsDouble) disconnect(machine string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held[machine] = false
}

// actionRoutesDouble routes the three actions until item 9 composes the full Agents handler.
type actionRoutesDouble struct {
	lgtmv1connect.UnimplementedAgentServiceHandler
	service *Service
}

func (h actionRoutesDouble) SendMessage(ctx context.Context, req *connect.Request[webv1.SendMessageRequest]) (*connect.Response[webv1.SendMessageResponse], error) {
	return h.service.SendMessage(ctx, req)
}

func (h actionRoutesDouble) CancelReply(ctx context.Context, req *connect.Request[webv1.CancelReplyRequest]) (*connect.Response[webv1.CancelReplyResponse], error) {
	return h.service.CancelReply(ctx, req)
}

func (h actionRoutesDouble) StopAgent(ctx context.Context, req *connect.Request[webv1.StopAgentRequest]) (*connect.Response[webv1.StopAgentResponse], error) {
	return h.service.StopAgent(ctx, req)
}

type actionsFixture struct {
	*leadReportsFixture
	commands   *actionCommandsDouble
	credential string
	client     lgtmv1connect.AgentServiceClient
	jsonClient lgtmv1connect.AgentServiceClient
	connected  string
}

func newActionsFixture(t *testing.T) *actionsFixture {
	t.Helper()
	f := newLeadReportsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations()),
		"The action fixture could not add the session schema.")
	sessions := auth.NewSessions(f.db, auth.Password{})
	credential, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal("The action fixture could not issue a session.")
	}
	commands := &actionCommandsDouble{
		State: link.NewState(f.db, f.registry, link.NewHub()), streams: map[string]string{}, held: map[string]bool{},
	}
	f.service = NewService(f.db, sessions, f.registry, commands, f.projects, nil, t.Context())
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The action fixture could not create its origin policy.")
	}
	router := api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Agents: actionRoutesDouble{service: f.service}})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	fixture := &actionsFixture{
		leadReportsFixture: f, commands: commands, credential: credential,
		client:     lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL),
		jsonClient: lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL, connect.WithProtoJSON()),
	}
	fixture.connected = fixture.connectedMachine(t)
	return fixture
}

// connectedMachine admits a Link stream and marks it held, as an approved current stream would be.
func (f *actionsFixture) connectedMachine(t *testing.T) string {
	t.Helper()
	machine, stream := f.machine(t), recordsID(t)
	_, err := f.commands.BecomeCurrent(t.Context(), machine, stream, "127.0.0.1", link.RunAnnouncement{ID: recordsID(t), FirstEventNumber: 1})
	requireRecordsWrite(t, err, "Link could not admit the scripted action stream.")
	f.commands.mu.Lock()
	f.commands.streams[machine] = stream
	f.commands.mu.Unlock()
	f.commands.connect(machine)
	return machine
}

func (f *actionsFixture) idleLead(t *testing.T, machine string) reportLead {
	t.Helper()
	lead := f.lead(t, machine, "working", true)
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireLead(t, lead, "idle", lead.run, 0, "", false, true, 1)
	return lead
}

// removeMachine applies the Agents side of removal with the Machines delete in one locked write.
func (f *actionsFixture) removeMachine(t *testing.T, machine string) {
	t.Helper()
	f.commands.disconnect(machine)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		// RemoveRunner deletes the record of the machine first.
		if err := f.registry.Delete(ctx, tx, machine); err != nil {
			return err
		}
		return f.service.RemoveMachine(ctx, tx, machine)
	})
}

func actionKey(t *testing.T) string {
	t.Helper()
	return "action-" + recordsID(t)
}

func wrongVersionID(id string) string {
	return id[:14] + "4" + id[15:]
}

func callAction[Req, Res any](t *testing.T, f *actionsFixture, call func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req, keys ...string) (*Res, error) {
	t.Helper()
	return callActionAs(t, f.credential, call, msg, keys...)
}

func callActionAs[Req, Res any](t *testing.T, credential string, call func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req, keys ...string) (*Res, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
	defer cancel()
	req := connect.NewRequest(msg)
	if credential != "" {
		req.Header().Add("Cookie", (&http.Cookie{Name: auth.CookieName, Value: credential}).String())
	}
	for _, key := range keys {
		req.Header().Add(store.RequestKeyHeader, key)
	}
	res, err := call(ctx, req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// directActionRequest calls the service without the router, so no session was verified.
func directActionRequest[Req any](msg *Req, key string) *connect.Request[Req] {
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, key)
	return req
}

func requireActionReply(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("The action failed with code %v.", connect.CodeOf(err))
	}
}

func requireActionRefusal(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var refusal *connect.Error
	if !errors.As(err, &refusal) {
		t.Errorf("The action was not refused. Want %v with %q.", code, sentence)
		return
	}
	if refusal.Code() != code || refusal.Message() != sentence {
		t.Errorf("The action was refused with %v %q. Want %v %q.", refusal.Code(), refusal.Message(), code, sentence)
	}
}

type actionObservation struct {
	lead     reportSnapshot
	receipts int
	commands int
	intents  int
}

func (f *actionsFixture) observe(t *testing.T, lead reportLead) actionObservation {
	t.Helper()
	return actionObservation{
		lead:     f.snapshot(t, lead),
		receipts: storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM receipts"),
		commands: storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action IN ('prompt', 'cancel_turn', 'stop_agent')`, lead.machine),
		intents: storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_stop_intents WHERE machine_id = $1", lead.machine),
	}
}

func (f *actionsFixture) requireNoAction(t *testing.T, lead reportLead, before actionObservation) {
	t.Helper()
	after := f.observe(t, lead)
	if after.lead != before.lead {
		t.Error("The action changed the lead, its thread, its project or the feed.")
	}
	if after.receipts != before.receipts || after.commands != before.commands || after.intents != before.intents {
		t.Errorf("The action changed receipts by %d, commands by %d and stop intents by %d. Want no change.",
			after.receipts-before.receipts, after.commands-before.commands, after.intents-before.intents)
	}
}

func (f *actionsFixture) requireLastTurn(t *testing.T, lead reportLead, turn int64) {
	t.Helper()
	if got := storetest.Scalar[int64](t, f.observer, "SELECT last_turn FROM agents WHERE id = $1", lead.agent); got != turn {
		t.Errorf("The lead's last turn is %d, want %d.", got, turn)
	}
}

func (f *actionsFixture) requireUserItem(t *testing.T, lead reportLead, number, revision int64, text string) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = $2 AND turn = $2
    AND revision = $3 AND kind = 'user' AND text = $4)`, lead.agent, number, revision, text) {
		t.Errorf("The thread lacks user item %d at revision %d with the exact message bytes.", number, revision)
	}
}

// agentCommands decodes the lead's unsettled commands of one kind and checks their lifetime.
func (f *actionsFixture) agentCommands(t *testing.T, lead reportLead, kind link.CommandKind) []*linkv1.Command {
	t.Helper()
	commands, _ := f.agentCommandIDs(t, lead, kind)
	return commands
}

func (f *actionsFixture) agentCommandIDs(t *testing.T, lead reportLead, kind link.CommandKind) ([]*linkv1.Command, []string) {
	t.Helper()
	if count := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = $2
    AND expires_at - created_at <> $3::interval`, lead.machine, string(kind), actionCommandTTLText); count != 0 {
		t.Errorf("%d %s commands do not expire after two minutes.", count, kind)
	}
	const unsettled = `FROM link_commands WHERE machine_id = $1 AND action = $2 AND outcome IS NULL ORDER BY seq`
	ids := storetest.Rows[string](t, f.observer, "SELECT id "+unsettled, lead.machine, string(kind))
	payloads := storetest.Rows[[]byte](t, f.observer, "SELECT payload "+unsettled, lead.machine, string(kind))
	if len(ids) != len(payloads) {
		t.Fatal("The unsettled commands changed while the fixture read them.")
	}
	var found []*linkv1.Command
	var foundIDs []string
	for i, payload := range payloads {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal("A stored agent command could not be decoded.")
		}
		agent := command.GetPrompt().GetAgentId() + command.GetCancelTurn().GetAgentId() + command.GetStopAgent().GetAgentId()
		if agent == lead.agent {
			found = append(found, command)
			foundIDs = append(foundIDs, ids[i])
		}
	}
	return found, foundIDs
}

func (f *actionsFixture) requireCancels(t *testing.T, lead reportLead, turns ...uint64) {
	t.Helper()
	cancels := f.agentCommands(t, lead, link.CommandCancelTurn)
	if len(cancels) != len(turns) {
		t.Errorf("The lead has %d unsettled cancellations, want %d.", len(cancels), len(turns))
		return
	}
	for i, turn := range turns {
		if !proto.Equal(cancels[i].GetCancelTurn(), &linkv1.CancelTurn{AgentId: lead.agent, StartId: lead.start, Turn: turn}) {
			t.Errorf("Cancellation %d does not name the exact agent, start and turn %d.", i+1, turn)
		}
	}
}

// requireStops checks the lead's unsettled stop commands and returns their identifiers.
func (f *actionsFixture) requireStops(t *testing.T, lead reportLead, want int) []string {
	t.Helper()
	stops, ids := f.agentCommandIDs(t, lead, link.CommandStopAgent)
	if len(stops) != want {
		t.Fatalf("The lead has %d unsettled stop commands, want %d.", len(stops), want)
	}
	for _, stop := range stops {
		if !proto.Equal(stop.GetStopAgent(), &linkv1.StopAgent{AgentId: lead.agent, StartId: lead.start}) {
			t.Error("A stop command does not name the exact agent and start.")
		}
	}
	return ids
}

// ownerIntent reads the time saved by the first owner stop of the exact start.
func (f *actionsFixture) ownerIntent(t *testing.T, lead reportLead) reportIntent {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3
    AND owner_requested_by = 'owner' AND NOT unknown_start)`, lead.machine, lead.agent, lead.start) {
		t.Fatal("The stop did not save one owner intent for the exact start.")
	}
	at := storetest.Scalar[time.Time](t, f.observer, `
SELECT requested_at FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3`,
		lead.machine, lead.agent, lead.start)
	return reportIntent{lead: lead, owner: proto.String("owner"), at: at}
}

// awaitLaterActionTime waits until both clocks have passed the saved request time.
func awaitLaterActionTime(t *testing.T, f *actionsFixture, at time.Time) {
	t.Helper()
	storetest.Poll(t, "a later request time", func() bool {
		return time.Since(at) > 5*time.Millisecond && storetest.Scalar[bool](t, f.observer,
			"SELECT clock_timestamp() > $1::timestamptz + interval '5 milliseconds'", at)
	})
}
