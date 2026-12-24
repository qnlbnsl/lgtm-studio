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
	t.Parallel()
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
	if err != nil || reply.GetTurn() != 4 {
		t.Fatalf("The resume after a missing session did not open the owner's turn 4 again: %v", err)
	}
	commands := f.resumeStarts(t, lead.machine)
	if len(commands) != 2 || commands[1].GetStartAgent().ResumeSessionId != nil ||
		commands[1].GetStartAgent().GetGoal() != initialRecordsGoal+"\n\n"+followUp {
		t.Fatal("A missing session did not restart with the original goal and the message that the agent never read.")
	}
	f.requireUserItem(t, lead, 4, 7, followUp)

	resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	resumed.run = recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, resumed.started(resumed.run))
	})
	active := func() string {
		return storetest.Scalar[string](t, f.observer, "SELECT state || ' ' || coalesce(active_turn, 0) || ' ' || last_item_number || ' ' || thread_revision FROM agents WHERE id = $1", lead.agent)
	}
	if got := active(); got != "working 4 6 7" {
		t.Errorf("The lead with the resumed start is %q, want that it works on turn 4.", got)
	}
	f.turnEnd(t, resumed, resumed.run, 4, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if got := active(); got != "idle 0 6 7" {
		t.Errorf("The lead after its turn is %q, want idle.", got)
	}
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
	t.Parallel()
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
	// The owner's stop reaches the runner while the resumed start prepares, so the runner ends it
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

func TestResumeRetriesOnlyTheUnstartedOwnerOpening(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, state, prefix string }{
		{"fresh", "starting", initialRecordsGoal + "\n\n"},
		{"repository", "starting", ""},
		{"saved", "stopped", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newActionsFixture(t)
			f.service.commands = resumeCommandFixture{f.commands}
			lead := f.lead(t, f.connected, tc.state, tc.state == "starting")
			if tc.name == "repository" {
				storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", lead.project)
			}
			f.signedInChoice(t, lead)
			fail := func() {
				t.Helper()
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
						AgentId: lead.agent, StartId: lead.start, RunId: recordsID(t),
						Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED,
					})
				})
			}
			prefix := tc.prefix
			resume := func(text, want, origin string) int64 {
				t.Helper()
				var turn int64
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					var err error
					turn, err = f.service.resumeAgent(ctx, tx, lead.agent, text)
					return err
				})
				lead.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", lead.agent)
				if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id=$1 AND number=$2 AND turn=$2
    AND kind='user' AND origin=$3 AND text=$4 AND start_id=$5)`, lead.agent, turn, origin, want, lead.start) {
					t.Fatalf("turn %d must show only %q from %s", turn, want, origin)
				}
				starts := f.resumeStarts(t, lead.machine)
				start := starts[len(starts)-1].GetStartAgent()
				if start.GetGoal() != prefix+want || start.GetOpeningTurn() != uint64(turn) {
					t.Fatalf("unexpected retry goal %q or opening turn %d", start.GetGoal(), start.GetOpeningTurn())
				}
				return turn
			}
			if tc.state == "starting" {
				fail()
			}
			if tc.name == "repository" {
				resume("", initialRecordsGoal, "owner")
				fail()
				resume("", initialRecordsGoal, "owner")
				fail()
			}
			const followUp = "  Investigate the failed check.  "
			first := resume(followUp, followUp, "owner")
			for range 2 {
				fail()
				if again := resume("", followUp, "owner"); again != first {
					t.Fatalf("The retry shows the message again in turn %d, want the owner's turn %d.", again, first)
				}
			}
			fail()
			// A new message follows the one that no start has delivered.
			const second = "Only summarize the error."
			prefix += followUp + "\n\n"
			resume(second, second, "owner")
			fail()
			prefix = tc.prefix + repeatLine + "\n" + followUp + "\n\n"
			turn := resume("", second, "owner")

			// Once a run actually starts, its opening is no longer pending,
			// even when the process exits before producing any output.
			lead.run = recordsID(t)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				if err := f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(lead.run)); err != nil {
					return err
				}
				return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
			})
			if storetest.Scalar[int64](t, f.observer, "SELECT last_turn FROM agents WHERE id=$1", lead.agent) != turn {
				t.Fatal("the completed start no longer owns the last turn")
			}
			prefix = ""
			resume("", carryOnMessage, "lgtm_studio")
		})
	}
}

func TestResumeExcludesStaleOrDeliveredOwnerOpenings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, change string }{
		{"different start", "UPDATE thread_items SET start_id=agent_id WHERE agent_id=$1 AND origin='owner'"},
		{"delivery receipt", "UPDATE thread_items SET delivery='began_turn' WHERE agent_id=$1 AND origin='owner'"},
		{"late run report", "UPDATE agents SET run_id=id WHERE id=$1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newActionsFixture(t)
			f.service.commands = resumeCommandFixture{f.commands}
			lead := f.lead(t, f.connected, "stopped", false)
			f.signedInChoice(t, lead)
			resume := func(message string) {
				t.Helper()
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					_, err := f.service.resumeAgent(ctx, tx, lead.agent, message)
					return err
				})
			}
			resume("Do not repeat.")
			start := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", lead.agent)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
					AgentId: lead.agent, StartId: start, RunId: recordsID(t),
					Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED,
				})
			})
			storetest.Exec(t, f.observer, tc.change, lead.agent)
			resume("")
			starts := f.resumeStarts(t, lead.machine)
			if len(starts) != 2 || starts[1].GetStartAgent().GetGoal() != carryOnMessage {
				t.Fatal("an empty retry repeated the old owner opening")
			}
		})
	}
}

// A message of the owner opens the next start until a start runs with it. What ended the start before,
// and what changed since, does not matter.
func TestResumeCarriesTheOwnersUnreadMessage(t *testing.T) {
	t.Parallel()
	const message, stopped = "Read the new report first.", linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED
	for _, tc := range []struct {
		name, message, change string
		reason                linkv1.AgentReportReason
		// goal is the goal of the next start, text its item in the thread and origin the sender.
		goal, text, origin string
		session, automatic bool
	}{
		{"missing session", message, "", linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING, initialRecordsGoal + "\n\n" + message, message, "owner", false, false},
		{"missing session without a message", "", "", linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING, initialRecordsGoal, initialRecordsGoal, "lgtm_studio", false, false},
		{"another sign-in", message, "UPDATE agents SET sign_in_id=id WHERE id=$1", linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED, message, message, "owner", true, false},
		{"no sign-in of Studio", message, "UPDATE agents SET sign_in_id=NULL,sign_in_revision=NULL WHERE id=$1", linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED, message, message, "owner", true, false},
		{"stop before the start", message, "", stopped, message, message, "owner", true, false},
		{"machine restart", message, "", linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED, message, message, "owner", true, true},
		{"machine restart without a message", "", "", linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED, restartMessage, restartMessage, "lgtm_studio", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newActionsFixture(t)
			f.service.commands = resumeCommandFixture{f.commands}
			lead := f.lead(t, f.connected, "stopped", false)
			f.signedInChoice(t, lead)
			resume := func(text string) {
				t.Helper()
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					_, err := f.service.resumeAgent(ctx, tx, lead.agent, text)
					return err
				})
			}
			resume(tc.message)
			lead.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", lead.agent)
			if tc.reason == stopped {
				f.intent(t, lead, false, true)
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(recordsID(t), tc.reason))
				})
			} else {
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
						AgentId: lead.agent, StartId: lead.start, RunId: recordsID(t), Reason: tc.reason})
				})
			}
			if tc.change != "" {
				storetest.Exec(t, f.observer, tc.change, lead.agent)
			}
			if tc.automatic {
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					_, err := f.service.resumeLocked(ctx, tx, lead.machine, lead.agent, resumeRequest{automatic: true})
					return err
				})
			} else {
				resume("")
			}
			starts := f.resumeStarts(t, lead.machine)
			start := starts[len(starts)-1].GetStartAgent()
			if len(starts) != 2 || start.GetGoal() != tc.goal || (start.ResumeSessionId != nil) != tc.session {
				t.Fatalf("The start %d has the goal %q and the session %q.", len(starts), start.GetGoal(), start.GetResumeSessionId())
			}
			if !storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id=$1 AND number=$2 AND origin=$3 AND text=$4)",
				lead.agent, int64(start.GetOpeningTurn()), tc.origin, tc.text) {
				t.Fatalf("The thread does not show %q from %s.", tc.text, tc.origin)
			}
		})
	}
}
