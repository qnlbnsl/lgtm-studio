package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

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
const SprintFiveAppRevision = 3

// ConnectSprintFiveAppPeer uses the existing enrollment fixture with a revision 3 signed Open.
func ConnectSprintFiveAppPeer(t *testing.T, ctx context.Context, client linkv1connect.LinkServiceClient, machine *machinetest.Machine) (
	*connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse], *linkv1.Welcome, error,
) {
	t.Helper()
	stream := client.Open(ctx)
	t.Cleanup(func() { _ = stream.CloseRequest(); _ = stream.CloseResponse() })
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal("The application peer could not generate its challenge nonce.")
	}
	hello := &linkv1.Hello{
		MachineId: machine.ID, LinkRevision: SprintFiveAppRevision, MachineNonce: nonce,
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
		t.Fatal("The application peer did not receive a revision 3 Welcome.")
	}
	return stream, welcome, nil
}

func TestAgentAppRegistration(t *testing.T) {
	t.Run("MountedServices", func(t *testing.T) {
		f := startProjectApp(t)
		discovery, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
		if err != nil {
			t.Fatal("The assembled application did not answer discovery.")
		}
		for _, name := range []string{lgtmv1connect.ProjectServiceName, lgtmv1connect.AgentServiceName} {
			if !slices.Contains(discovery.Msg.GetServices(), name) {
				t.Errorf("The assembled application did not advertise %s.", name)
			}
		}
		if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM schema_migrations WHERE part='agents' AND version=1)
			AND EXISTS (SELECT FROM schema_migrations WHERE part='link' AND version=4)`) {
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
			if saved.GetClientId() == machine.ID && saved.GetHarness() == "claude" &&
				saved.GetDescription().GetAdapterVersion() == "fixture-adapter" {
				return
			}
		}
		t.Fatal("The reported description did not reach the expected saved choice.")
	})

	t.Run("DuplicateRouteRefusesStartup", func(t *testing.T) {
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
}

func describeAppHarness(t *testing.T, f *projectApp, peer *projectPeer, machineID string) {
	t.Helper()
	version := "fixture-harness"
	// The description command and event acknowledgement can arrive in either order.
	number := peer.mark + 1
	peer.send(t, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: &linkv1.Event{
		Number: number, Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
			Harnesses: []*linkv1.Harness{{Name: "claude", Version: &version}},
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
	if command.GetId() == "" || command.GetDescribeHarness().GetHarness() != "claude" {
		t.Fatal("The installed harness report did not queue its description command.")
	}
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
		CommandId: command.GetId(), Harness: "claude",
		Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
			AdapterVersion: "fixture-adapter", SignedIn: true,
			Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "Auto"}},
		}},
	}}})
	peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
}

func TestAgentAppShutdown(t *testing.T) {
	cfg, _ := appConfig(t)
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
	unblock()
	storetest.Receive(t, "the held Agents sweep exiting", exited)
	if stopped.Wait(t) != nil {
		t.Fatal("The application did not finish draining after its sweep exited.")
	}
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
		machines: lgtmv1connect.NewClientServiceClient(owner, cfg.PublicURL),
	}
	machine, peer, message := prepareAppLead(t, f)
	message.Goal = "Preserve the lead and checkout across an aborted release."
	reply, err := f.web.CreateProject(t.Context(), projectRequest(message, "integrated-release-rollback"))
	if err != nil || reply == nil {
		t.Fatal("The protected create did not bind an exact start for the release fixture.")
	}
	start := requireAppLeadStart(t, f, peer, reply.Msg, message.Goal)
	return SprintFiveAppReleaseFixture{Machine: machine, Stream: peer.stream, Mark: peer.mark, AgentID: reply.Msg.GetLeadAgentId(), StartID: start}
}
