package servertest_test

import (
	"math"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/app"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link/machinetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The tests of this file prove that every time limit of app.Limits is settable, and that a zero field keeps the
// production value. A short limit reaches the same end state as the production value, within a few seconds.
// The scripted machine behaves like the real client: it answers a command as expired only after the expiry that
// the server delivered with it.

const (
	// The production values. They are pinned here, apart from the server's constants.
	limitsProductionProjectStart = 5 * time.Minute
	limitsProductionFolderWait   = 25 * time.Second
	limitsProductionAgentTurn    = 2 * time.Minute
	limitsProductionAgentStop    = 2 * time.Minute
	limitsProductionAgentSweep   = 30 * time.Second

	// limitsShort is the short lifetime of a command in these tests.
	limitsShort = 2 * time.Second
	// limitsShortSweep is the short interval of the agent sweep.
	limitsShortSweep = 500 * time.Millisecond
	// limitsMargin bounds the scheduling delay of one step after a short limit passes, with the race detector and load.
	limitsMargin = 5 * time.Second

	limitsNoAnswer = "The machine did not answer the folder request."
)

type limitsFixture struct {
	// launched is taken before the server starts. The first tick of the agent sweep comes after it.
	launched time.Time
	server   *servertest.Server
	machine  *machinetest.Machine
	observer *pgx.Conn
	projects lgtmv1connect.ProjectServiceClient
	agents   lgtmv1connect.AgentServiceClient
	peer     *revisionThreePeer
}

// newLimitsFixture starts a server with the limits and a scripted machine that is ready for starts.
func newLimitsFixture(t *testing.T, limits app.Limits) *limitsFixture {
	t.Helper()
	f := &limitsFixture{launched: time.Now()}
	f.server = servertest.Start(t, servertest.Options{Password: revisionThreePassword, Limits: limits})
	machine, clients := joinFixtureWiringMachine(t, f.server)
	approveFixtureWiringMachine(t, clients, machine.ID)
	f.machine = machine
	f.observer = fixtureLinkObserver(t, f.server)
	web := revisionThreeWebClient(t, f.server)
	f.projects = lgtmv1connect.NewProjectServiceClient(web, f.server.URL)
	f.agents = lgtmv1connect.NewAgentServiceClient(web, f.server.URL)
	root := revisionThreeRoot
	f.peer = connectRevisionThree(t, f.server.Link(), machine, 0)
	f.peer.event(t, revisionThreeFacts("Limits", &root))
	version := "fixture-harness"
	f.peer.awaitAck(t, f.peer.sendEvent(t, &linkv1.Event{Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
		Harnesses: []*linkv1.Harness{{Name: revisionThreeHarness, Version: &version}},
	}}}))
	describe := f.peer.awaitCommand(t, "the description command", func(command *linkv1.Command) bool {
		return command.GetDescribeHarness().GetHarness() == revisionThreeHarness
	})
	f.peer.event(t, &linkv1.Event{Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
		CommandId: describe.GetId(), Harness: revisionThreeHarness,
		Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
			AdapterVersion: revisionThreeAdapter, SignedIn: true, Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "Auto"}},
		}},
	}}})
	f.peer.result(t, describe, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, f.peer.written)
	f.peer.event(t, revisionThreeInventory())
	return f
}

// createLead creates a repository and a project, and returns the lead and its delivered start command.
func (f *limitsFixture) createLead(t *testing.T, name string) (string, *linkv1.Command) {
	t.Helper()
	repository := createProbeRepository(t, f.peer, f.projects, f.machine.ID, revisionThreeRoot, name)
	f.peer.heartbeat(t)
	reply, err := f.projects.CreateProject(t.Context(), keyedRequest(&webv1.CreateProjectRequest{
		ClientId: f.machine.ID, RepositoryId: repository, Goal: revisionThreeGoal, Harness: revisionThreeHarness,
	}, "fixture-limits-project-"+name))
	if err != nil {
		t.Fatalf("The project was not created. Received code %s.", connect.CodeOf(err))
	}
	lead := reply.Msg.GetLeadAgentId()
	start := f.peer.awaitCommand(t, "the start of the lead", func(command *linkv1.Command) bool {
		return command.GetStartAgent().GetAgentId() == lead
	})
	return lead, start
}

// runLead reports the start of the lead and the end of its goal turn, so the lead is idle.
func (f *limitsFixture) runLead(t *testing.T, lead string, start *linkv1.Command) {
	t.Helper()
	f.peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
		AgentId: lead, StartId: start.GetId(), RunId: f.machine.RunID, SessionId: "limits-session",
	}}})
	f.peer.result(t, start, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, f.peer.written)
	f.peer.event(t, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
		AgentId: lead, StartId: start.GetId(), RunId: f.machine.RunID, Turn: 1,
		Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
	}}})
	f.waitLead(t, "the lead to be idle after its goal", lead, "idle")
}

func (f *limitsFixture) waitLead(t *testing.T, what, lead, state string) {
	t.Helper()
	storetest.Poll(t, what, func() bool {
		return storetest.Scalar[bool](t, f.observer, "SELECT state=$2 FROM agents WHERE id=$1", lead, state)
	})
}

// requireLifetime reads the stored lifetime of a command and checks that the delivered expiry is the stored one.
func (f *limitsFixture) requireLifetime(t *testing.T, command *linkv1.Command, want time.Duration, what string) {
	t.Helper()
	var seconds float64
	var expires time.Time
	if err := f.observer.QueryRow(t.Context(), `SELECT extract(epoch FROM expires_at - created_at)::float8, expires_at
		FROM link_commands WHERE id=$1`, command.GetId()).Scan(&seconds, &expires); err != nil {
		t.Fatalf("The observer could not read the lifetime of %s.", what)
	}
	if got := time.Duration(math.Round(seconds * float64(time.Second))); got != want {
		t.Fatalf("%s was stored with a lifetime of %v. Want %v.", what, got, want)
	}
	if command.GetExpiresAt() == nil || !command.GetExpiresAt().AsTime().Equal(expires) {
		t.Fatalf("%s was delivered without its stored expiry.", what)
	}
}

// expire waits, as the real client does, until the delivered expiry has passed, and answers the command as expired.
// Heartbeats keep the stream fresh meanwhile.
func (f *limitsFixture) expire(t *testing.T, command *linkv1.Command) {
	t.Helper()
	deadline := command.GetExpiresAt().AsTime()
	if time.Until(deadline) > limitsShort+limitsMargin {
		t.Fatalf("The command expires in %v. A short limit was set.", time.Until(deadline).Round(time.Millisecond))
	}
	for time.Now().Before(deadline.Add(100 * time.Millisecond)) {
		f.peer.heartbeat(t)
		select {
		case <-time.After(min(time.Second, time.Until(deadline.Add(100*time.Millisecond)))):
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	f.peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED, f.peer.written)
	storetest.Poll(t, "the expired result to be stored", func() bool {
		return storetest.Scalar[bool](t, f.observer, "SELECT COALESCE(outcome='expired', false) FROM link_commands WHERE id=$1", command.GetId())
	})
}

func (f *limitsFixture) hasNote(t *testing.T, lead string, note webv1.ThreadNoteKind) bool {
	t.Helper()
	return storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id=$1 AND note_kind=$2)", lead, int32(note))
}

func requireWithin(t *testing.T, since time.Time, limit time.Duration, what string) {
	t.Helper()
	if elapsed := time.Since(since); elapsed > limit+limitsMargin {
		t.Fatalf("%s took %v. With the short limit of %v it takes at most %v.", what, elapsed.Round(time.Millisecond), limit, limit+limitsMargin)
	}
}

func TestLimitsProjectStart(t *testing.T) {
	t.Run("Short", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{ProjectStart: limitsShort})
		began := time.Now()
		lead, start := f.createLead(t, "start-short")
		f.requireLifetime(t, start, limitsShort, "The start of the lead")
		f.expire(t, start)
		f.waitLead(t, "the lead to fail as not delivered", lead, "failed")
		if !storetest.Scalar[bool](t, f.observer, "SELECT failure_reason='start_not_delivered' FROM agents WHERE id=$1", lead) {
			t.Fatal("The expired start did not fail the lead as not delivered.")
		}
		requireWithin(t, began, limitsShort, "The expiry of the start")
	})
	t.Run("ZeroIsProduction", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{})
		_, start := f.createLead(t, "start-zero")
		f.requireLifetime(t, start, limitsProductionProjectStart, "The start of the lead")
	})
}

func TestLimitsAgentTurn(t *testing.T) {
	t.Run("Short", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{AgentTurn: limitsShort})
		lead, start := f.createLead(t, "turn-short")
		f.runLead(t, lead, start)
		began := time.Now()
		if _, err := f.agents.SendMessage(t.Context(), keyedRequest(&webv1.SendMessageRequest{AgentId: lead, Text: "first message"},
			"fixture-limits-message-1")); err != nil {
			t.Fatalf("The message was refused with code %s.", connect.CodeOf(err))
		}
		prompt := f.peer.awaitCommand(t, "the prompt", func(command *linkv1.Command) bool {
			return command.GetPrompt().GetAgentId() == lead
		})
		f.requireLifetime(t, prompt, limitsShort, "The prompt")
		f.expire(t, prompt)
		f.waitLead(t, "the lead to be idle after the expired prompt", lead, "idle")
		if !f.hasNote(t, lead, webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED) {
			t.Fatal("The expired prompt did not note the message as not delivered.")
		}
		requireWithin(t, began, limitsShort, "The expiry of the prompt")

		// A cancellation of a turn has the same lifetime.
		reply, err := f.agents.SendMessage(t.Context(), keyedRequest(&webv1.SendMessageRequest{AgentId: lead, Text: "second message"},
			"fixture-limits-message-2"))
		if err != nil {
			t.Fatalf("The second message was refused with code %s.", connect.CodeOf(err))
		}
		second := f.peer.awaitCommand(t, "the second prompt", func(command *linkv1.Command) bool {
			return command.GetPrompt().GetTurn() == reply.Msg.GetTurn()
		})
		f.peer.result(t, second, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, f.peer.written)
		began = time.Now()
		if _, err := f.agents.CancelReply(t.Context(), keyedRequest(&webv1.CancelReplyRequest{AgentId: lead, Turn: reply.Msg.GetTurn()},
			"fixture-limits-cancel")); err != nil {
			t.Fatalf("The cancellation was refused with code %s.", connect.CodeOf(err))
		}
		cancel := f.peer.awaitCommand(t, "the cancellation", func(command *linkv1.Command) bool {
			return command.GetCancelTurn().GetTurn() == reply.Msg.GetTurn()
		})
		f.requireLifetime(t, cancel, limitsShort, "The cancellation")
		f.expire(t, cancel)
		storetest.Poll(t, "the expired cancellation to be noted", func() bool {
			return f.hasNote(t, lead, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED)
		})
		requireWithin(t, began, limitsShort, "The expiry of the cancellation")
	})
	t.Run("ZeroIsProduction", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{})
		lead, start := f.createLead(t, "turn-zero")
		f.runLead(t, lead, start)
		reply, err := f.agents.SendMessage(t.Context(), keyedRequest(&webv1.SendMessageRequest{AgentId: lead, Text: "zero message"},
			"fixture-limits-message-zero"))
		if err != nil {
			t.Fatalf("The message was refused with code %s.", connect.CodeOf(err))
		}
		prompt := f.peer.awaitCommand(t, "the prompt", func(command *linkv1.Command) bool {
			return command.GetPrompt().GetAgentId() == lead
		})
		f.requireLifetime(t, prompt, limitsProductionAgentTurn, "The prompt")
		f.peer.result(t, prompt, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, f.peer.written)
		if _, err := f.agents.CancelReply(t.Context(), keyedRequest(&webv1.CancelReplyRequest{AgentId: lead, Turn: reply.Msg.GetTurn()},
			"fixture-limits-cancel-zero")); err != nil {
			t.Fatalf("The cancellation was refused with code %s.", connect.CodeOf(err))
		}
		cancel := f.peer.awaitCommand(t, "the cancellation", func(command *linkv1.Command) bool {
			return command.GetCancelTurn().GetTurn() == reply.Msg.GetTurn()
		})
		f.requireLifetime(t, cancel, limitsProductionAgentTurn, "The cancellation")
	})
}

// stopRunningLead starts a lead, stops it and returns the lead, its start and the delivered stop.
func (f *limitsFixture) stopRunningLead(t *testing.T, name string) (string, *linkv1.Command, *linkv1.Command) {
	t.Helper()
	lead, start := f.createLead(t, name)
	f.runLead(t, lead, start)
	if _, err := f.agents.StopAgent(t.Context(), keyedRequest(&webv1.StopAgentRequest{AgentId: lead}, "fixture-limits-stop-"+name)); err != nil {
		t.Fatalf("The stop was refused with code %s.", connect.CodeOf(err))
	}
	stop := f.peer.awaitCommand(t, "the stop", func(command *linkv1.Command) bool {
		return command.GetStopAgent().GetAgentId() == lead && command.GetStopAgent().GetStartId() == start.GetId()
	})
	return lead, start, stop
}

func TestLimitsAgentStopAndSweep(t *testing.T) {
	t.Run("Short", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{AgentStop: limitsShort, AgentSweep: limitsShortSweep})
		lead, start, stop := f.stopRunningLead(t, "stop-short")
		f.requireLifetime(t, stop, limitsShort, "The stop")
		f.expire(t, stop)
		expired := time.Now()
		fresh := f.peer.awaitCommand(t, "a fresh stop for the same start", func(command *linkv1.Command) bool {
			return command.GetStopAgent().GetStartId() == start.GetId() && command.GetId() != stop.GetId()
		})
		requireWithin(t, expired, limitsShortSweep, "The fresh stop after the expired stop")
		f.requireLifetime(t, fresh, limitsShort, "The fresh stop")
		f.peer.result(t, fresh, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, f.peer.written)
		f.peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: lead, StartId: start.GetId(), RunId: f.machine.RunID, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		}}})
		f.waitLead(t, "the lead to stop after the fresh stop", lead, "stopped")
		if !storetest.Scalar[bool](t, f.observer, "SELECT NOT holds_folder FROM agents WHERE id=$1", lead) {
			t.Fatal("The stopped lead kept its folder.")
		}
	})
	t.Run("ZeroStopIsProduction", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{AgentSweep: limitsShortSweep})
		_, _, stop := f.stopRunningLead(t, "stop-zero")
		f.requireLifetime(t, stop, limitsProductionAgentStop, "The stop")
	})
	// The sweep runs at startup and then once in each interval. With the production interval, no sweep runs in the
	// first thirty seconds after the launch, so no fresh stop follows the expired one in that time.
	t.Run("ZeroSweepIsProduction", func(t *testing.T) {
		t.Parallel()
		// The watch lasts at least four seconds, eight short intervals, and ends two seconds before the first production tick.
		const settleBy, watchFor, watchEnd = 24 * time.Second, 6 * time.Second, limitsProductionAgentSweep - 2*time.Second
		f := newLimitsFixture(t, app.Limits{AgentStop: limitsShort})
		_, start, stop := f.stopRunningLead(t, "sweep-zero")
		f.expire(t, stop)
		settled := time.Since(f.launched)
		if settled > settleBy {
			t.Fatalf("The expired stop settled %v after the launch. The fixture must settle it within %v to watch the interval.",
				settled.Round(time.Millisecond), settleBy)
		}
		stopWatch := make(chan struct{})
		timer := time.AfterFunc(min(settled+watchFor, watchEnd)-settled, func() { close(stopWatch) })
		defer timer.Stop()
		f.peer.heartbeat(t)
		if fresh := f.peer.awaitCommandWhile(t, "no fresh stop", func(command *linkv1.Command) bool {
			return command.GetStopAgent().GetStartId() == start.GetId() && command.GetId() != stop.GetId()
		}, stopWatch); fresh != nil {
			t.Fatalf("A fresh stop came %v after the launch. A zero interval means the production sweep of %v.",
				time.Since(f.launched).Round(time.Millisecond), limitsProductionAgentSweep)
		}
		if storetest.Scalar[bool](t, f.observer, `SELECT command_id IS NOT NULL FROM agent_stop_intents
			WHERE machine_id=$1 AND start_id=$2`, f.machine.ID, start.GetId()) {
			t.Fatal("The stop intent took a fresh command before the first production sweep.")
		}
	})
}

// beginUnansweredCreation starts a repository creation whose MakeRepository the scripted machine never answers.
func (f *limitsFixture) beginUnansweredCreation(t *testing.T, name string) (*storetest.Task[revisionThreeCall[webv1.CreateRepositoryResponse]], time.Time) {
	t.Helper()
	began := time.Now()
	creation := beginRepositoryCreation(t, f.projects, f.machine.ID, name, "fixture-limits-repository-"+name)
	awaitCreationCommand(t, f.peer, creation, name, "the unanswered creation command")
	return creation, began
}

func TestLimitsFolderWait(t *testing.T) {
	t.Run("Short", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{FolderWait: limitsShort})
		creation, began := f.beginUnansweredCreation(t, "wait-short")
		got := creation.Wait(t)
		elapsed := time.Since(began)
		requireRevisionThreeStatus(t, got.err, connect.CodeDeadlineExceeded, limitsNoAnswer, "The unanswered creation")
		if elapsed < limitsShort {
			t.Fatalf("The unanswered creation ended after %v, before the folder wait of %v.", elapsed.Round(time.Millisecond), limitsShort)
		}
		requireWithin(t, began, limitsShort, "The unanswered creation")
		if !storetest.Scalar[bool](t, f.observer, `SELECT count(*)=1 AND bool_and(state='open') FROM folder_operations
			WHERE machine_id=$1 AND kind='create'`, f.machine.ID) {
			t.Fatal("The end of the folder wait did not leave the operation open.")
		}
	})
	t.Run("ZeroIsProduction", func(t *testing.T) {
		t.Parallel()
		f := newLimitsFixture(t, app.Limits{})
		creation, began := f.beginUnansweredCreation(t, "wait-zero")
		watch := limitsShort + limitsMargin
		if watch >= limitsProductionFolderWait {
			t.Fatal("The watch must end before the production folder wait.")
		}
		select {
		case <-creation.Done():
			t.Fatalf("The unanswered creation ended after %v. A zero folder wait means the production %v.",
				time.Since(began).Round(time.Millisecond), limitsProductionFolderWait)
		case <-time.After(watch):
		}
	})
}
