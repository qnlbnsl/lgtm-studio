package agents

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestResumeStartAndCleanup(t *testing.T) {
	f := newActionsFixture(t)
	f.service.commands = resumeCommandFixture{f.commands}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The action route supplies a verified session until the public resume route is registered.
	server := httptest.NewServer(api.NewHandler(api.Options{
		Origins: origins, Sessions: f.service.sessions, Agents: resumeRoutesFixture{service: f.service},
	}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	resume := func(key string, lead reportLead, text string) (*webv1.SendMessageResponse, error) {
		return callAction(t, f, client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: text}, key)
	}

	lead := f.lead(t, f.connected, "starting", true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(recordsID(t)))
	})
	firstRun := storetest.Scalar[string](t, f.observer, "SELECT run_id FROM agents WHERE id = $1", lead.agent)
	f.turnEnd(t, lead, firstRun, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.intent(t, lead, false, true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(firstRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})

	_, err = resume(actionKey(t), lead, "")
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "The harness is not signed in on the machine.")
	f.signedInChoice(t, lead)

	const followUp = "Continue with the recovered files."
	key := actionKey(t)
	reply, err := resume(key, lead, followUp)
	if err != nil {
		t.Fatalf("The stopped agent did not resume: %v", err)
	}
	newStart := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	if newStart == lead.start || reply.GetTurn() != 4 {
		t.Fatalf("The resume returned start %q and turn %d, want a new start and turn 4.", newStart, reply.GetTurn())
	}
	resumed := lead
	resumed.start = newStart
	f.requireLead(t, resumed, "starting", "", 0, "", false, true, 4)
	f.requireNote(t, lead, 3, 1, 3, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_RESUMED)
	f.requireUserItem(t, lead, 4, 4, followUp)
	f.requireResumeHold(t, lead, newStart, true)
	command := f.resumeStarts(t, lead.machine)
	if len(command) != 1 || command[0].GetStartAgent().GetResumeSessionId() != "scripted-session" ||
		command[0].GetStartAgent().GetGoal() != followUp {
		t.Fatal("The resume did not queue the saved session and the owner's message.")
	}

	f.commands.disconnect(lead.machine)
	replayed, err := resume(key, lead, followUp)
	if err != nil || replayed.GetTurn() != reply.GetTurn() {
		t.Fatalf("The retry while disconnected did not return the stored turn: %v", err)
	}
	f.commands.connect(lead.machine)
	f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(firstRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	f.requireResumeHold(t, lead, newStart, true)

	resumed.run = recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
			AgentId: lead.agent, StartId: newStart, RunId: resumed.run,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING,
		})
	})
	f.requireLead(t, resumed, "failed", "", 0, "session_missing", true, false, 5)
	f.requireResumeHold(t, lead, newStart, false)

	reply, err = resume(actionKey(t), lead, " \t")
	if err != nil || reply.GetTurn() != 7 {
		t.Fatalf("The resume after a missing session did not open turn 7: %v", err)
	}
	commands := f.resumeStarts(t, lead.machine)
	if len(commands) != 2 || commands[1].GetStartAgent().ResumeSessionId != nil ||
		commands[1].GetStartAgent().GetGoal() != initialRecordsGoal {
		t.Fatal("A missing session did not restart with the original goal.")
	}
	if origin := storetest.Scalar[string](t, f.observer,
		"SELECT origin FROM thread_items WHERE agent_id = $1 AND number = 7", lead.agent); origin != "lgtm_studio" {
		t.Fatalf("The opening message of the new session had origin %q, want LGTM Studio.", origin)
	}
	// The opening item of the new session holds the original goal, also for a lead whose workflow
	// has no project phase (review round 1 of the four decisions, finding 6).
	if text := storetest.Scalar[string](t, f.observer,
		"SELECT text FROM thread_items WHERE agent_id = $1 AND number = 7", lead.agent); text != initialRecordsGoal {
		t.Fatalf("The opening message of the new session holds %q, want the original goal.", text)
	}

	resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	resumed.run = recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, resumed.started(resumed.run))
	})
	f.requireLead(t, resumed, "working", resumed.run, 7, "", false, true, 7)
	f.turnEnd(t, resumed, resumed.run, 7, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireLead(t, resumed, "idle", resumed.run, 0, "", false, true, 7)
}

func (f *actionsFixture) resumeStarts(t *testing.T, machine string) []*linkv1.Command {
	t.Helper()
	payloads := storetest.Rows[[]byte](t, f.observer, `
SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'start_agent' ORDER BY seq`, machine)
	commands := make([]*linkv1.Command, 0, len(payloads))
	for _, payload := range payloads {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal(err)
		}
		commands = append(commands, command)
	}
	return commands
}

func (f *actionsFixture) signedInChoice(t *testing.T, lead reportLead) {
	t.Helper()
	id := recordsID(t)
	f.fixtureStudioSignIn(id)
	choice, err := proto.Marshal(&webv1.HarnessChoice{Harness: "claude", SignInId: proto.String(id), Result: &webv1.HarnessChoice_Description{
		Description: &webv1.HarnessDescription{SignedIn: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE agents SET sign_in_id=$2,sign_in_revision=1 WHERE id=$1", lead.agent, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO harness_choices (id, machine_id, harness, present, result)
SELECT $1, machine_id, harness, true, $3 FROM agents WHERE id = $2`, recordsID(t), lead.agent, choice)
		return err
	})
}

func (f *actionsFixture) requireResumeHold(t *testing.T, lead reportLead, start string, want bool) {
	t.Helper()
	held := storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM folder_holds WHERE folder_id = $1 AND agent_id = $2 AND start_id = $3)`,
		lead.folder, lead.agent, start)
	if held != want {
		t.Fatalf("The hold for start %q was %t, want %t.", start, held, want)
	}
}

type resumeRoutesFixture struct {
	lgtmv1connect.UnimplementedAgentServiceHandler
	service *Service
}

func (h resumeRoutesFixture) SendMessage(ctx context.Context, req *connect.Request[webv1.SendMessageRequest]) (*connect.Response[webv1.SendMessageResponse], error) {
	resume := connect.NewRequest(&webv1.ResumeAgentRequest{AgentId: req.Msg.AgentId, Text: &req.Msg.Text})
	for _, key := range req.Header().Values(store.RequestKeyHeader) {
		resume.Header().Add(store.RequestKeyHeader, key)
	}
	reply, err := h.service.ResumeAgent(ctx, resume)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.SendMessageResponse{Turn: reply.Msg.Turn}), nil
}

type resumeCommandFixture struct{ *actionCommandsDouble }

func (f resumeCommandFixture) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if command.GetStartAgent() == nil {
		return f.actionCommandsDouble.EnqueueCommand(ctx, tx, machine, command, ttl)
	}
	// Keep the command as submitted to Link while its revision 4 command handling is built separately.
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	payload, err := proto.Marshal(command)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, 'start_agent', $3, transaction_timestamp(),
    transaction_timestamp() + $4::bigint * interval '1 microsecond')`, id, machine, payload, ttl.Microseconds())
	return id, err
}

// A stop that reaches a resumed start before AgentStarted keeps the saved conversation, so the
// next Resume asks for the same session again (review rv-int, finding 4).
func TestResumeStoppedBeforeStartKeepsSession(t *testing.T) {
	f := newActionsFixture(t)
	f.service.commands = resumeCommandFixture{f.commands}
	lead := f.lead(t, f.connected, "starting", true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(recordsID(t)))
	})
	firstRun := storetest.Scalar[string](t, f.observer, "SELECT run_id FROM agents WHERE id = $1", lead.agent)
	f.intent(t, lead, false, true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(firstRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	f.signedInChoice(t, lead)
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{
		Origins: origins, Sessions: f.service.sessions, Agents: resumeRoutesFixture{service: f.service},
	}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	resume := func() {
		t.Helper()
		if _, err := callAction(t, f, client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent}, actionKey(t)); err != nil {
			t.Fatalf("The stopped agent did not resume: %v", err)
		}
	}

	resume()
	resumed := lead
	resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	// The owner's stop reaches the client while the resumed start prepares, so the client ends it
	// before AgentStarted with the stop's reason.
	f.intent(t, resumed, false, true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, resumed.ended(recordsID(t), linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", lead.agent); state != "stopped" {
		t.Fatalf("The resumed start stopped before AgentStarted reached %q, want stopped.", state)
	}

	resume()
	starts := f.resumeStarts(t, lead.machine)
	if len(starts) != 2 || starts[1].GetStartAgent().GetResumeSessionId() != "scripted-session" {
		t.Fatal("The Resume after a stop before AgentStarted did not ask for the saved session.")
	}
}
