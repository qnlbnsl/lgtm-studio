package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link/machinetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// SprintFiveAppRevision pins active application fixtures to the joint cutover.
// From sprint 6 the joint cutover is link revision 12.
const SprintFiveAppRevision = 12

// SprintFiveAppStream is the stream of a scripted runner. Its heartbeats go beside the frames of the test, so
// each frame is sent alone, and Receive returns no answer to a heartbeat.
type SprintFiveAppStream struct {
	*connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse]
	sending sync.Mutex
}

func (s *SprintFiveAppStream) Send(frame *linkv1.OpenRequest) error {
	s.sending.Lock()
	defer s.sending.Unlock()
	return s.BidiStreamForClient.Send(frame)
}

func (s *SprintFiveAppStream) CloseRequest() error {
	s.sending.Lock()
	defer s.sending.Unlock()
	return s.BidiStreamForClient.CloseRequest()
}

func (s *SprintFiveAppStream) Receive() (*linkv1.OpenResponse, error) {
	for {
		frame, err := s.BidiStreamForClient.Receive()
		if err != nil || frame.GetHeartbeatAck() == nil {
			return frame, err
		}
	}
}

// keepAppStream gives a stream that finished its handshake the heartbeats of a runner, until ctx ends.
func keepAppStream(ctx context.Context, open *connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse]) *SprintFiveAppStream {
	s := &SprintFiveAppStream{BidiStreamForClient: open}
	go s.beat(ctx)
	return s
}

// beat keeps the connection as a runner does. The server ends a connection without a heartbeat for
// 30 seconds, whatever else arrives on it.
func (s *SprintFiveAppStream) beat(ctx context.Context) {
	ticker := time.NewTicker(link.HeartbeatTimeout / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Heartbeat{Heartbeat: &linkv1.Heartbeat{}}}) != nil {
				return
			}
		}
	}
}

// ConnectSprintFiveAppPeer uses the existing enrollment fixture with a revision 4 signed Open. The stream
// sends heartbeats until ctx ends or the stream closes.
func ConnectSprintFiveAppPeer(t *testing.T, ctx context.Context, client linkv1connect.LinkServiceClient, machine *machinetest.Machine) (
	*SprintFiveAppStream, *linkv1.Welcome, error,
) {
	t.Helper()
	stream := client.Open(ctx)
	t.Cleanup(func() { _ = stream.CloseRequest(); _ = stream.CloseResponse() })
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal("The application peer could not generate its challenge nonce.")
	}
	hello := &linkv1.Hello{ScopesPreviewPackages: true,
		MachineId: machine.ID, LinkRevision: SprintFiveAppRevision, MachineNonce: nonce, StartAgentModelPolicyVersion: 2, GenerateTextModelPolicyVersion: 2,
		RunId: machine.RunID, FirstEventNumber: machine.FirstEventNumber,
		AcknowledgedEventNumber: machine.AcknowledgedEventNumber, LastEventNumber: machine.LastEventNumber,
	}
	if err := stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Hello{Hello: hello}}); err != nil {
		return nil, nil, err
	}
	frame, err := stream.Receive()
	if err != nil {
		return nil, nil, err
	}
	challenge := frame.GetChallenge()
	proofText := func(role string) []byte {
		text := append([]byte("lgtm-link-v1 "+role+"\x00"), byte(len(machine.ID)))
		text = append(text, machine.ID...)
		text = append(text, nonce...)
		return append(text, challenge.GetServerNonce()...)
	}
	if len(challenge.GetServerNonce()) != 32 ||
		!ed25519.Verify(machine.ServerKey, proofText("server"), challenge.GetServerSignature()) {
		t.Fatal("The application peer did not receive a verifiable challenge.")
	}
	signature := ed25519.Sign(machine.Key, proofText("machine"))
	if err := stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Proof{Proof: &linkv1.Proof{MachineSignature: signature}}}); err != nil {
		return nil, nil, err
	}
	frame, err = stream.Receive()
	if err != nil {
		return nil, nil, err
	}
	welcome := frame.GetWelcome()
	if welcome.GetLinkRevision() != SprintFiveAppRevision || welcome.GetState() == nil {
		t.Fatal("The application peer did not receive a revision 5 Welcome.")
	}
	return keepAppStream(ctx, stream), welcome, nil
}

func TestAgentAppRegistration(t *testing.T) {
	t.Parallel()
	t.Run("MountedServices", func(t *testing.T) {
		t.Parallel()
		f := startProjectApp(t)
		discovery, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
		if err != nil {
			t.Fatal("The assembled application did not answer discovery.")
		}
		// StreamService carries the website's watches over one connection (issue 1864).
		for _, name := range []string{lgtmv1connect.ProjectServiceName, lgtmv1connect.AgentServiceName, lgtmv1connect.StreamServiceName} {
			if !slices.Contains(discovery.Msg.GetServices(), name) {
				t.Errorf("The assembled application did not advertise %s.", name)
			}
		}
		if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM schema_migrations WHERE part='agents' AND version>=1)
			AND EXISTS (SELECT FROM schema_migrations WHERE part='link' AND version>=5)`) {
			t.Error("Startup did not apply the Agents and Link manifests before listening.")
		}

		client := lgtmv1connect.NewAgentServiceClient(f.http, f.cfg.PublicURL)
		leads, err := client.WatchAgents(t.Context(), connect.NewRequest(&webv1.WatchAgentsRequest{}))
		if err != nil {
			t.Fatal("The protected lead watch was not mounted.")
		}
		defer leads.Close()
		if !leads.Receive() || leads.Msg().GetAll() == nil || len(leads.Msg().GetAll().GetAgents()) != 0 {
			t.Error("The lead watch did not read an empty snapshot from the new database.")
		}
		choices, err := client.WatchHarnessChoices(t.Context(), connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			t.Fatal("The protected harness choices watch was not mounted.")
		}
		defer choices.Close()
		if !choices.Receive() || choices.Msg().GetAll() == nil || len(choices.Msg().GetAll().GetChoices()) != 0 {
			t.Fatal("The harness choices watch did not read an empty snapshot from the new database.")
		}

		machine := f.join(t)
		peer := f.online(t, machine)
		describeAppHarness(t, f, peer, machine.ID)
		for i := 0; i < 2; i++ {
			if !choices.Receive() {
				t.Fatal("A typed description report did not update the protected choices watch.")
			}
			saved := choices.Msg().GetSaved()
			if saved.GetRunnerId() == machine.ID && saved.GetHarness() == "codex" &&
				saved.GetDescription().GetAdapterVersion() == "fixture-adapter" {
				return
			}
		}
		t.Fatal("The reported description did not reach the expected saved choice.")
	})

	t.Run("DuplicateRouteRefusesStartup", func(t *testing.T) {
		t.Parallel()
		cfg, _ := appConfig(t)
		output := new(fixtureLog)
		seams := agentAppSeams{beforeAgentHooks: func(state *link.State) error {
			return state.RegisterPart(link.PartHooks{ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
				link.ReportHarnessDescribed: func(context.Context, *store.Tx, string, *linkv1.Event) error { return nil },
			}})
		}}
		server, err := Start(withAgentAppSeams(t.Context(), seams), cfg, slog.New(slog.NewJSONHandler(output, nil)))
		if server != nil {
			_ = server.Close()
			t.Error("Startup admitted a duplicate typed route.")
		}
		if err == nil || !strings.Contains(err.Error(), "A link part route is already registered.") {
			t.Error("Startup did not return the duplicate-route refusal.")
		}
		if strings.Contains(output.String(), readyMessage) {
			t.Error("Startup reported readiness after the route collision.")
		}
		requireClosed(t, cfg.ListenAddr)
	})

	// Repair of item 9, finding 1 of the review post-build-item-9: both registrations succeed,
	// so only the startup seal can refuse these owner sets before the listener opens.
	t.Run("IncompleteOwnerRefusesStartup", func(t *testing.T) {
		t.Parallel()
		ctx := withAgentHookEdit(t.Context(), func(hooks *link.PartHooks) {
			// The seal alone requires this report owner; the stream has no fallback refusal for it.
			delete(hooks.ReportApplied, link.ReportHarnessesFound)
		})
		requireAppSealRefusal(t, ctx)
	})
	t.Run("MisassignedOwnerRefusesStartup", func(t *testing.T) {
		t.Parallel()
		seams := agentAppSeams{beforeAgentHooks: func(state *link.State) error {
			// A third inventory participant collides with no route, so its registration succeeds.
			return state.RegisterPart(link.PartHooks{
				AgentStartsApplied: func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error { return nil },
			})
		}}
		requireAppSealRefusal(t, withAgentAppSeams(t.Context(), seams))
	})
}

// appSealRefusal is the fixed diagnostic of the startup seal for an incomplete or misassigned owner set.
const appSealRefusal = "The link part owners are incomplete or misassigned."

// requireAppSealRefusal starts the application through its normal entry point and requires the
// seal's refusal, no readiness line and a closed listener.
func requireAppSealRefusal(t *testing.T, ctx context.Context) {
	t.Helper()
	cfg, _ := appConfig(t)
	output := new(fixtureLog)
	server, err := Start(ctx, cfg, slog.New(slog.NewJSONHandler(output, nil)))
	if server != nil {
		_ = server.Close()
		t.Error("Startup admitted an incomplete or misassigned owner set.")
	}
	if err == nil || !strings.Contains(err.Error(), appSealRefusal) {
		t.Error("Startup did not return the fixed refusal of the owner seal.")
	}
	if strings.Contains(output.String(), readyMessage) {
		t.Error("Startup reported readiness with an incomplete or misassigned owner set.")
	}
	requireClosed(t, cfg.ListenAddr)
}

func describeAppHarness(t *testing.T, f *projectApp, peer *projectPeer, machineID string) {
	t.Helper()
	version := "fixture-harness"
	// The description command and event acknowledgement can arrive in either order.
	number := peer.mark + 1
	peer.send(t, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: &linkv1.Event{
		Number: number, Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
			Harnesses: []*linkv1.Harness{{Name: "codex", Version: &version}},
		}},
	}}})
	var command *linkv1.Command
	for acknowledged := false; !acknowledged || command == nil; {
		frame := peer.receive(t)
		switch {
		case frame.GetEventAck().GetThrough() == number && !acknowledged:
			acknowledged = true
			peer.mark = number
			if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=1 FROM link_commands
				WHERE machine_id=$1 AND action='describe_harness' AND outcome IS NULL`, machineID) {
				t.Fatal("The acknowledged installed harness report did not store one description command.")
			}
		case frame.GetCommand().GetDescribeHarness() != nil && command == nil:
			command = frame.GetCommand()
		default:
			t.Fatal("The link sent an unexpected frame while discovering the installed harness.")
		}
	}
	if command.GetId() == "" || command.GetDescribeHarness().GetHarness() != "codex" {
		t.Fatal("The installed harness report did not queue its description command.")
	}
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
		CommandId: command.GetId(), Harness: "codex",
		Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
			AdapterVersion: "fixture-adapter", SignedIn: true,
			Models: []*linkv1.HarnessModel{{Id: "gpt-6.1-sol", Label: "Sol", CanonicalModel: proto.String("gpt-6.1-sol"), LaunchTiers: []webv1.ModelLaunchTier{webv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}, Efforts: []*linkv1.HarnessOption{{Id: "medium", Label: "Medium"}, {Id: "high", Label: "High"}}}},
			Modes:  []*linkv1.HarnessOption{{Id: "agent", Label: "Automatic review"}},
		}},
	}}})
	peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
}

func TestAgentAppShutdown(t *testing.T) {
	t.Parallel()
	cfg, obs := appConfig(t)
	release, unblock := storetest.Signal(t)
	returned := make(chan *store.Store, 1)
	exited := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server, err := Start(withAgentAppSeams(ctx, agentAppSeams{afterAgentSweep: func(db *store.Store) {
		returned <- db
		<-release
		close(exited)
	}}), cfg, nil)
	if err != nil {
		t.Fatal("The application did not start for the shutdown check.")
	}
	t.Cleanup(func() { _ = server.Close() })
	defer unblock()

	owner := appClient(t)
	owner.Timeout = storetest.ObservationTimeout
	signIn(t, owner, cfg)
	client := lgtmv1connect.NewAgentServiceClient(owner, cfg.PublicURL)
	watch, err := client.WatchAgents(t.Context(), connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil {
		t.Fatal("The idle protected lead watch did not open.")
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatal("The idle protected lead watch did not send its initial snapshot.")
	}
	// Repair of item 9, finding 3: the shared follower's feed listener is the observed lifetime.
	storetest.Poll(t, "the shared follower's feed listener opening", func() bool { return appFeedListeners(t, obs) == 1 })

	cancel()
	db := storetest.Receive(t, "the Agents sweep returning after cancellation", returned)
	if watch.Receive() || connect.CodeOf(watch.Err()) != connect.CodeUnavailable {
		t.Fatal("Shutdown did not drain the idle lead watch with the stopping refusal.")
	}
	stopped := storetest.Start(t, server.Wait)
	select {
	case <-stopped.Done():
		t.Fatal("Startup closed before its Agents sweep returned.")
	case <-time.After(250 * time.Millisecond):
	}
	probe, stopProbe := context.WithTimeout(t.Context(), time.Second)
	defer stopProbe()
	if err := db.Read(probe, func(ctx context.Context, tx *store.ReadTx) error {
		var one int
		return tx.QueryRow(ctx, "SELECT 1").Scan(&one)
	}); err != nil {
		t.Fatal("Startup closed the shared Store while its Agents sweep was held.")
	}
	// Release begins once the listener has closed, so the follower must outlive this window.
	storetest.Poll(t, "the application listener closing during shutdown", func() bool {
		c, err := net.DialTimeout("tcp", cfg.ListenAddr, time.Second)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
	for observed := 0; observed < 10; observed++ {
		if appFeedListeners(t, obs) != 1 {
			t.Fatal("Startup closed the shared follower while its Agents sweep was held.")
		}
		time.Sleep(25 * time.Millisecond)
	}
	unblock()
	storetest.Receive(t, "the held Agents sweep exiting", exited)
	if stopped.Wait(t) != nil {
		t.Fatal("The application did not finish draining after its sweep exited.")
	}
	storetest.Poll(t, "the shared follower closing after its sweep exited", func() bool { return appFeedListeners(t, obs) == 0 })
}

// appFeedListeners counts the database sessions of this test database that listen for feed changes.
// The shared follower holds exactly one such session from its start until Close returns.
func appFeedListeners(t *testing.T, obs *pgx.Conn) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, obs, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid() AND query = 'LISTEN lgtm_feed_changed'`)
}

// SprintFiveAppReleaseFixture identifies the real project start used by the rollback check.
type SprintFiveAppReleaseFixture struct {
	Machine *machinetest.Machine
	Stream  *projectLinkStream
	Mark    uint64
	AgentID string
	StartID string
}

// PrepareSprintFiveAppRelease creates a lead and leaves its start pending on the scripted peer.
func PrepareSprintFiveAppRelease(t *testing.T, cfg config.Config, obs *pgx.Conn, owner *http.Client, linkClient linkv1connect.LinkServiceClient) SprintFiveAppReleaseFixture {
	t.Helper()
	f := &projectApp{
		cfg: cfg, obs: obs, http: owner, link: linkClient,
		web:      lgtmv1connect.NewProjectServiceClient(owner, cfg.PublicURL),
		machines: lgtmv1connect.NewRunnerServiceClient(owner, cfg.PublicURL),
	}
	// The rollback check is about the release of the folder hold, which a repository project keeps.
	machine, peer, message := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_REPOSITORY)
	message.Goal = "Preserve the lead and checkout across an aborted release."
	reply, err := f.web.CreateProject(t.Context(), projectRequest(message, "integrated-release-rollback"))
	if err != nil || reply == nil {
		t.Fatalf("The protected create did not bind an exact start for the release fixture: %v", err)
	}
	start := requireAppLeadStart(t, f, peer, reply.Msg, message.Goal)
	return SprintFiveAppReleaseFixture{Machine: machine, Stream: peer.stream, Mark: peer.mark, AgentID: reply.Msg.GetLeadAgentId(), StartID: start}
}

// TestAgentAppMachineRemoval is check A21 through the assembled application: the owner removes the
// machine of a working lead with no pending command. Repair of item 9, finding 2 of the review
// post-build-item-9: only the installed Agents removal callback fails the lead, closes its turn and
// clears its hold, while the project, the goal and the thread stay.
func TestAgentAppMachineRemoval(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	// The removal must clear the lead's folder hold, which a repository project keeps.
	machine, peer, message := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_REPOSITORY)
	message.Goal = "Keep the conversation after the machine is removed."
	reply, err := f.web.CreateProject(t.Context(), projectRequest(message, "integrated-removal-working-lead"))
	if err != nil || reply == nil {
		t.Fatalf("The protected create did not start the lead for the removal check: %v", err)
	}
	agentID, projectID := reply.Msg.GetLeadAgentId(), reply.Msg.GetProjectId()
	start := requireAppLeadStart(t, f, peer, reply.Msg, message.Goal)
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
		AgentId: agentID, StartId: start, RunId: machine.RunID, SessionId: "integrated-removal-session", ObservedSelection: &webv1.ModelObservedSelection{ResolutionId: reply.Msg.ModelResolution.Id, Selection: proto.CloneOf(reply.Msg.ModelResolution.Selection), Placement: proto.CloneOf(reply.Msg.ModelResolution.Placement)},
	}}})
	peer.result(t, &linkv1.Command{Id: start, Attempt: 1}, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
	storetest.Poll(t, "the start settling before the removal", func() bool {
		return storetest.Scalar[bool](t, f.obs, `SELECT NOT EXISTS (
			SELECT FROM link_commands WHERE machine_id=$1 AND outcome IS NULL)`, machine.ID)
	})
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM agents
		WHERE id=$1 AND state='working' AND active_turn=1 AND holds_folder)`, agentID) ||
		!storetest.Scalar[bool](t, f.obs, "SELECT EXISTS (SELECT FROM repository_folders WHERE held_by_agent_id=$1)", agentID) {
		t.Fatal("The fixture lead was not working on turn 1 with its folder held before the removal.")
	}

	f.remove(t, machine.ID, "integrated-removal-of-working-lead")

	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM agents
		WHERE id=$1 AND project_id=$2 AND machine_id=$3 AND state='failed' AND failure_reason='machine_removed'
		  AND NOT failure_before_start AND active_turn IS NULL AND NOT holds_folder)`, agentID, projectID, machine.ID) {
		t.Error("Removing the machine did not record the working lead as failed by removal with its turn closed and hold clear.")
	}
	if storetest.Scalar[bool](t, f.obs, "SELECT EXISTS (SELECT FROM repository_folders WHERE held_by_agent_id=$1)", agentID) {
		t.Error("Removing the machine left a folder held by the failed lead.")
	}
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM projects
		WHERE id=$1 AND lead_agent_id=$2 AND goal=$3)`, projectID, agentID, message.Goal) {
		t.Error("Removing the machine did not keep the project and its goal.")
	}
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM thread_items
		WHERE agent_id=$1 AND number=1 AND turn=1 AND kind='user' AND text=$2)`, agentID, message.Goal) ||
		storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM thread_items
		WHERE agent_id=$1 AND turn=1 AND kind='note' AND note_kind=$2`,
			agentID, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)) != 1 {
		t.Error("Removing the machine did not keep the thread and close its turn with one failure note.")
	}

	// The protected lead watch reads the same final lead from the committed snapshot.
	leads, err := lgtmv1connect.NewAgentServiceClient(f.http, f.cfg.PublicURL).
		WatchAgents(t.Context(), connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil {
		t.Fatal("The protected lead watch did not open after the removal.")
	}
	defer leads.Close()
	if !leads.Receive() || leads.Msg().GetAll() == nil {
		t.Fatal("The protected lead watch did not send its snapshot after the removal.")
	}
	var lead *webv1.Agent
	for _, agent := range leads.Msg().GetAll().GetAgents() {
		if agent.GetId() == agentID {
			lead = agent
		}
	}
	if lead == nil || lead.GetProjectId() != projectID || lead.GetState() != webv1.AgentState_AGENT_STATE_FAILED ||
		lead.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_MACHINE_REMOVED ||
		lead.GetFailure().GetBeforeStart() || lead.GetHoldsFolder() {
		t.Error("The lead watch did not show the lead as failed by machine removal with its folder free.")
	}
}
