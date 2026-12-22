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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestCompactAgent covers a compaction by hand. CompactAgent on an idle agent stores the note
// "Compaction requested.", which begins a turn, and the command Compact for that turn, and the
// agent works. The runner's note of a compaction lands in that turn, and the turn ends as any turn
// does. A working agent is refused. A harness without a compaction command ends the turn with the
// note that the compaction failed, and the agent becomes idle.
func TestCompactAgent(t *testing.T) {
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
	compact := func() (uint64, error) {
		t.Helper()
		response, err := callAction(t, f.actionsFixture, client.CompactAgent, &webv1.CompactAgentRequest{AgentId: lead.agent}, actionKey(t))
		return response.GetTurn(), err
	}

	turn, err := compact()
	requireActionReply(t, err)
	if turn != 2 {
		t.Fatalf("The compaction began turn %d, want 2.", turn)
	}
	f.requireCompactionTurn(t, lead, turn)
	commands := f.extraCommands(t, lead, link.CommandCompact)
	if len(commands) != 1 || !proto.Equal(commands[0].GetCompact(), &linkv1.Compact{AgentId: lead.agent, StartId: lead.start, Turn: turn}) {
		t.Fatalf("The compaction queued %d Compact commands, want one for turn %d.", len(commands), turn)
	}
	if _, err := compact(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("A compaction of a working agent returned %v, want failed_precondition.", connect.CodeOf(err))
	} else {
		requireActionRefusal(t, err, connect.CodeFailedPrecondition, "The agent is already answering.")
	}

	// The runner's note of the compaction belongs to the turn, and the turn ends.
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyThreadOutput(ctx, tx, lead.machine, &linkv1.ThreadOutput{
			AgentId: lead.agent, StartId: lead.start, RunId: lead.run, ItemId: recordsID(t), Turn: turn,
			Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
			Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED}},
		})
	})
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'note' AND note_kind = $3)`,
		lead.agent, int64(turn), int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)) {
		t.Error("The runner's note of a compaction did not become the note that the conversation was compacted.")
	}
	f.endTurnWithChoices(t, lead, turn)
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", lead.agent); state != "idle" {
		t.Errorf("The agent is %s after the compaction's turn ended, want idle.", state)
	}

	// A harness without a compaction command refuses Compact as unsupported.
	turn, err = compact()
	requireActionReply(t, err)
	f.requireCompactionTurn(t, lead, turn)
	commands = f.extraCommands(t, lead, link.CommandCompact)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleCompact(ctx, tx, link.Settlement{MachineID: lead.machine, Command: commands[len(commands)-1], Outcome: link.OutcomeUnsupported})
	})
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", lead.agent); state != "idle" {
		t.Errorf("The agent is %s after an unsupported compaction, want idle.", state)
	}
	f.requireChoicesNote(t, lead, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_FAILED, "")
}

func TestRefusedCompactKeepsItsNoteAfterATerminalPrompt(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.idleLead(t, f.connected)
	var turn uint64
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE agents SET start_mode = $2 WHERE id = $1", lead.agent, modeInteractive); err != nil {
			return err
		}
		var err error
		turn, err = f.service.compactAgent(ctx, tx, lead.machine, actionLead{
			agentID: lead.agent, startID: &lead.start, state: "idle",
		})
		return err
	})
	commands := f.extraCommands(t, lead, link.CommandCompact)
	if turn == 0 || len(commands) != 1 {
		t.Fatalf("The fixture opened compaction turn %d and queued %d commands.", turn, len(commands))
	}
	terminalID := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyThreadOutput(ctx, tx, lead.machine, &linkv1.ThreadOutput{
			AgentId: lead.agent, StartId: lead.start, RunId: lead.run, ItemId: recordsID(t),
			TerminalTurnId: &terminalID, Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "Check the result."},
		})
	})
	terminalStillActive := func() bool {
		return storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (
    SELECT FROM agents a JOIN thread_items i ON i.agent_id = a.id AND i.number = a.active_turn
    WHERE a.id = $1 AND a.state = 'working' AND i.terminal_turn_id = $2
)`, lead.agent, terminalID)
	}
	if !terminalStillActive() {
		t.Fatal("The terminal prompt did not displace the compaction turn.")
	}
	for range 2 {
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.SettleCompact(ctx, tx, link.Settlement{
				MachineID: lead.machine, Command: commands[0], Outcome: link.OutcomeFailed,
			})
		})
	}
	if count := storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'note' AND note_kind = $3
`, lead.agent, int64(turn), int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_FAILED)); count != 1 {
		t.Errorf("The original compaction turn has %d failure notes, want 1.", count)
	}
	if !terminalStillActive() {
		t.Error("Settling the refused Compact changed the terminal turn.")
	}
}

// requireCompactionTurn checks that the note "Compaction requested." begins the agent's active turn.
func (f *actionsFixture) requireCompactionTurn(t *testing.T, lead reportLead, turn uint64) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT a.state = 'working' AND a.active_turn = $2 AND i.kind = 'note' AND i.note_kind = $3 AND i.turn = $2
FROM agents AS a JOIN thread_items AS i ON i.agent_id = a.id AND i.number = $2
WHERE a.id = $1`, lead.agent, int64(turn), int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTION_REQUESTED)) {
		t.Errorf("The note that the compaction was requested does not begin the active turn %d.", turn)
	}
}
