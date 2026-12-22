package agents

import (
	"context"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestAgentChoices covers SetAgentChoices on a living agent. An idle agent gets SetChoices at once,
// and a done command changes its model and effort with a note that names both labels. A working
// agent keeps the request until its turn ends, and the command goes out then. A failed command keeps
// the old choice with its note. A choice that the machine does not offer is refused. A replaced
// command that is done applies its values, while the newer request still waits.
func TestAgentChoices(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET model_id = 'first', effort_id = 'first-effort' WHERE id = $1", lead.agent)
		return err
	})

	requireActionRefusal(t, f.setChoices(t, lead.agent, "unknown", nil), connect.CodeFailedPrecondition,
		"The selected agent choice is not available on this machine.")
	requireActionRefusal(t, f.setChoices(t, lead.agent, "second", proto.String("first-effort")), connect.CodeFailedPrecondition,
		"The selected agent choice is not available on this machine.")

	// A working agent keeps the request until its turn ends.
	requireActionReply(t, f.setChoices(t, lead.agent, "second", proto.String("second-effort")))
	if commands := f.choiceCommands(t, lead); len(commands) != 0 {
		t.Fatalf("A working agent got %d SetChoices commands before its turn ended.", len(commands))
	}
	f.requireChoices(t, lead, "first", "first-effort", "second", "second-effort")
	f.endTurnWithChoices(t, lead, 1)
	commands := f.choiceCommands(t, lead)
	if len(commands) != 1 || !proto.Equal(commands[0].GetSetChoices(), &linkv1.SetChoices{
		AgentId: lead.agent, StartId: lead.start, ModelId: "second", EffortId: proto.String("second-effort"),
	}) {
		t.Fatalf("The end of the turn queued %d SetChoices commands, want one with the requested values.", len(commands))
	}
	f.settleChoices(t, commands[0], link.OutcomeDone)
	f.requireChoices(t, lead, "second", "second-effort", "", "")
	f.requireChoicesNote(t, lead, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED, "Second model · Second effort")

	// An idle agent gets the command at once. A failed command keeps the old choice.
	requireActionReply(t, f.setChoices(t, lead.agent, "first", nil))
	commands = f.choiceCommands(t, lead)
	if len(commands) != 2 || commands[1].GetSetChoices().GetModelId() != "first" || commands[1].GetSetChoices().EffortId != nil {
		t.Fatal("An idle agent did not get SetChoices at once with the model and no effort.")
	}
	f.settleChoices(t, commands[1], link.OutcomeFailed)
	f.requireChoices(t, lead, "second", "second-effort", "", "")
	f.requireChoicesNote(t, lead, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_NOT_CHANGED, "")

	// A newer request replaces an older one. The older command that is done applies its values, and
	// the newer request still waits for its own command.
	requireActionReply(t, f.setChoices(t, lead.agent, "first", proto.String("first-effort")))
	older := f.choiceCommands(t, lead)[2]
	requireActionReply(t, f.setChoices(t, lead.agent, "second", nil))
	newer := f.choiceCommands(t, lead)[3]
	f.settleChoices(t, older, link.OutcomeDone)
	f.requireChoices(t, lead, "first", "first-effort", "second", "")
	f.settleChoices(t, newer, link.OutcomeDone)
	f.requireChoices(t, lead, "second", "", "", "")
	f.requireChoicesNote(t, lead, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED, "Second model")
}

// TestFinalAgentChoices covers an agent whose start ended. A stopped agent stores a new choice at
// once, without a command and without a note, also while its machine is away, and its resume
// carries the choice. A request that waits when the agent ends becomes its stored choice.
func TestFinalAgentChoices(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	requireActionReply(t, f.setChoices(t, lead.agent, "second", proto.String("second-effort")))
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	f.requireChoices(t, lead, "second", "second-effort", "", "")

	notes := f.choicesNoteCount(t, lead)
	f.commands.disconnect(f.connected)
	requireActionReply(t, f.setChoices(t, lead.agent, "first", proto.String("first-effort")))
	f.requireChoices(t, lead, "first", "first-effort", "", "")
	if commands := f.choiceCommands(t, lead); len(commands) != 0 {
		t.Error("A final agent's choice queued a SetChoices command.")
	}
	if got := f.choicesNoteCount(t, lead); got != notes {
		t.Error("A final agent's choice added a note.")
	}

	f.commands.connect(f.connected)
	if _, err := f.resume(t, lead.agent, "Continue."); err != nil {
		t.Fatalf("The stopped lead could not be resumed: %v", err)
	}
	if start := f.lastStart(t); start.GetModelId() != "first" || start.GetEffortId() != "first-effort" {
		t.Errorf("The resume carries model %q and effort %q, want the stored choice.", start.GetModelId(), start.GetEffortId())
	}
}

// TestSetAgentChoicesRoute calls SetAgentChoices through the public router: a key is required, a
// blank model is invalid, a repeated key stores the request once, and a sign-in is not available
// until the sign-ins of part 6 reach the agents.
func TestSetAgentChoicesRoute(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.idleLead(t, f.connected)
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The route fixture could not create its origin policy.")
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	call := func(request *webv1.SetAgentChoicesRequest, keys ...string) error {
		t.Helper()
		_, err := callAction(t, f.actionsFixture, client.SetAgentChoices, request, keys...)
		return err
	}

	if err := call(&webv1.SetAgentChoicesRequest{AgentId: lead.agent, ModelId: "second"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("A call without a request key returned %v, want invalid_argument.", connect.CodeOf(err))
	}
	requireActionRefusal(t, call(&webv1.SetAgentChoicesRequest{AgentId: lead.agent}, actionKey(t)),
		connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	requireActionRefusal(t, call(&webv1.SetAgentChoicesRequest{AgentId: lead.agent, ModelId: "second", SignInId: proto.String(recordsID(t))}, actionKey(t)),
		connect.CodeFailedPrecondition, "The selected sign-in cannot be used on this machine.")
	key := actionKey(t)
	request := &webv1.SetAgentChoicesRequest{AgentId: lead.agent, ModelId: "second", EffortId: proto.String("second-effort")}
	requireActionReply(t, call(request, key))
	requireActionReply(t, call(request, key))
	if commands := f.choiceCommands(t, lead); len(commands) != 1 {
		t.Errorf("The request and its repeat queued %d SetChoices commands, want 1.", len(commands))
	}
}

// setChoices runs the write of SetAgentChoices and maps its error as the call does.
func (f *workersFixture) setChoices(t *testing.T, agentID, model string, effort *string) error {
	t.Helper()
	err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.setAgentChoices(ctx, tx, agentID, model, effort)
	})
	if err != nil {
		return choicesWriteError(err)
	}
	return nil
}

// endTurnWithChoices applies a finished turn as the Agents hooks do: a held choice goes out first.
func (f *workersFixture) endTurnWithChoices(t *testing.T, lead reportLead, turn uint64) {
	t.Helper()
	report := &linkv1.TurnEnded{AgentId: lead.agent, StartId: lead.start, RunId: lead.run, Turn: turn,
		Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.SendChoicesAtTurnEnd(ctx, tx, lead.machine, report); err != nil {
			return err
		}
		return f.service.ApplyTurnEnded(ctx, tx, lead.machine, report)
	})
}

// extraCommands decodes every command of one kind of the agent in the order Link stored them, with
// their identifiers. The fixture settles a command through the Agents part only, so Link keeps no
// outcome for it.
func (f *actionsFixture) extraCommands(t *testing.T, lead reportLead, kind link.CommandKind) []*linkv1.Command {
	t.Helper()
	const unsettled = `FROM link_commands WHERE machine_id = $1 AND action = $2 ORDER BY seq`
	ids := storetest.Rows[string](t, f.observer, "SELECT id "+unsettled, lead.machine, string(kind))
	payloads := storetest.Rows[[]byte](t, f.observer, "SELECT payload "+unsettled, lead.machine, string(kind))
	if len(ids) != len(payloads) {
		t.Fatal("The unsettled commands changed while the fixture read them.")
	}
	var found []*linkv1.Command
	for i, payload := range payloads {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal("A stored command could not be decoded.")
		}
		if command.GetSetChoices().GetAgentId()+command.GetCompact().GetAgentId() == lead.agent {
			command.Id = ids[i]
			found = append(found, command)
		}
	}
	return found
}

func (f *actionsFixture) choiceCommands(t *testing.T, lead reportLead) []*linkv1.Command {
	t.Helper()
	return f.extraCommands(t, lead, link.CommandSetChoices)
}

// settleChoices applies the outcome of a SetChoices command, as Link's machine-locked settlement does.
func (f *actionsFixture) settleChoices(t *testing.T, command *linkv1.Command, outcome link.SettlementOutcome) {
	t.Helper()
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleChoices(ctx, tx, link.Settlement{MachineID: f.connected, Command: command, Outcome: outcome})
	})
}

// requireChoices checks the stored and the requested model and effort. An empty string means none.
func (f *actionsFixture) requireChoices(t *testing.T, lead reportLead, model, effort, requestedModel, requestedEffort string) {
	t.Helper()
	got := storetest.Rows[string](t, f.observer, `
SELECT unnest(ARRAY[coalesce(model_id, ''), coalesce(effort_id, ''), coalesce(requested_model_id, ''), coalesce(requested_effort_id, '')])
FROM agents WHERE id = $1`, lead.agent)
	want := []string{model, effort, requestedModel, requestedEffort}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Errorf("The agent stores model, effort, requested model and requested effort %q, want %q.", got, want)
	}
}

func (f *actionsFixture) requireChoicesNote(t *testing.T, lead reportLead, note webv1.ThreadNoteKind, subject string) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT note_kind = $2 AND coalesce(note_subject, '') = $3 FROM thread_items WHERE agent_id = $1 ORDER BY number DESC LIMIT 1`,
		lead.agent, int32(note), subject) {
		t.Errorf("The last item of the agent is not the note %v with the subject %q.", note, subject)
	}
}

func (f *actionsFixture) choicesNoteCount(t *testing.T, lead reportLead) int {
	t.Helper()
	return storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM thread_items WHERE agent_id = $1 AND note_kind IN ($2, $3)`, lead.agent,
		int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED), int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_NOT_CHANGED))
}
