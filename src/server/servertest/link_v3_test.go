package servertest_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link/machinetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// Item 7 of the server link plan proves the assembled revision 3 application and its live byte boundaries.
// Cases that need the joint candidate carry one marked skip each. The other cases run today.

const (
	// testedLinkRevision is pinned independently of the server and scripted peer constants.
	// Revision 4 keeps every budget of revision 3, so these checks run at the current revision.
	testedLinkRevision = 10

	revisionThreeOuterBudget       = 65536
	revisionThreeInnerBudget       = 49152
	revisionThreeDescriptionBudget = 32768

	revisionThreePassword = "fixture revision three password"
	revisionThreeRoot     = "/srv/lgtm-fixture/repositories"
	revisionThreeHarness  = "claude"
	revisionThreeAdapter  = "fixture-adapter"
	revisionThreeGoal     = "Keep the fixture repository tidy and report what changed."
	// revisionThreePadField is unknown to every link message.
	revisionThreePadField protowire.Number = 100

	sentenceOutcomeUnknown    = "The outcome of the folder request is unknown."
	sentencePathUnusable      = "The folder path cannot be used."
	sentenceCheckingAgents    = "The machine is checking its running agents."
	sentenceHarnessCannotLead = "This harness cannot start a lead yet."
	sentenceChoiceUnavailable = "The selected agent choice is not available on this machine."
	// The readiness probe requests a well-formed harness absent from its inventory.
	revisionThreeProbeHarness = "codex"
	sentenceLinkMessageBroken = "The link message broke a rule of the contract."
)

func revisionThreeID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal("The fixture could not generate an identifier.")
	}
	return id
}

// revisionThreeLink returns a Link runner over the fixture's cleartext HTTP/2 transport with runner options.
func revisionThreeLink(server *servertest.Server, options ...connect.ClientOption) linkv1connect.LinkServiceClient {
	return linkv1connect.NewLinkServiceClient(&http.Client{Transport: server.HTTPClient.Transport}, server.URL, options...)
}

// revisionThreeWebClient signs in and returns a website runner that outlives the 25-second folder wait.
func revisionThreeWebClient(t *testing.T, server *servertest.Server) *http.Client {
	t.Helper()
	server.Clients(t)
	client := *server.HTTPClient
	client.Timeout = 0
	return &client
}

func keyedRequest[T any](msg *T, key string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, key)
	return req
}

func requireRevisionThreeStatus(t *testing.T, err error, code connect.Code, sentence, what string) {
	t.Helper()
	var status *connect.Error
	if !errors.As(err, &status) || status.Code() != code || status.Message() != sentence {
		t.Fatalf("%s did not return %s with %q. Received code %s.", what, code, sentence, connect.CodeOf(err))
	}
}

// revisionThreePeer drives one signed stream of the scripted machine.
// A receiver goroutine forwards frames. Only the test goroutine sends.
type revisionThreePeer struct {
	machine *machinetest.Machine
	stream  *fixtureWiringStream
	welcome *linkv1.Welcome
	frames  chan fixtureWiringReply
	// written is the highest event number that the scripted runner wrote.
	written uint64
	acked   uint64
	acks    int
	ended   error
	pending []*linkv1.Command
	close   func()
}

func connectRevisionThree(t *testing.T, client linkv1connect.LinkServiceClient, machine *machinetest.Machine, mark uint64) *revisionThreePeer {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	stream, welcome, err := machine.Connect(ctx, client)
	if err != nil || stream == nil || welcome.GetState() == nil {
		cancel()
		t.Fatalf("The scripted machine did not complete the signed handshake. Received code %s.", connect.CodeOf(err))
	}
	p := &revisionThreePeer{
		machine: machine, stream: stream, welcome: welcome,
		frames: make(chan fixtureWiringReply, 1024), written: mark, acked: mark,
	}
	p.close = sync.OnceFunc(func() {
		cancel()
		_ = stream.CloseRequest()
		_ = stream.CloseResponse()
	})
	t.Cleanup(p.close)
	go func() {
		for {
			frame, err := stream.Receive()
			select {
			case p.frames <- fixtureWiringReply{frame: frame, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	if welcome.GetLinkRevision() != testedLinkRevision {
		t.Fatalf("The server sent a revision %d Welcome. Want revision %d.", welcome.GetLinkRevision(), testedLinkRevision)
	}
	if welcome.GetLastEventNumber() != mark {
		t.Fatalf("Welcome reported mark %d. Want %d.", welcome.GetLastEventNumber(), mark)
	}
	return p
}

// step reads one frame. It answers SetState, records acknowledgements and queues other commands.
func (p *revisionThreePeer) step(t *testing.T) {
	t.Helper()
	p.stepWhile(t, nil)
}

// stepWhile reads one frame like step. It returns false without a frame when stop closes first.
func (p *revisionThreePeer) stepWhile(t *testing.T, stop <-chan struct{}) bool {
	t.Helper()
	if p.ended != nil {
		t.Fatalf("The stream already ended with code %s.", connect.CodeOf(p.ended))
	}
	var reply fixtureWiringReply
	select {
	case reply = <-p.frames:
	case <-stop:
		return false
	case <-time.After(storetest.ObservationTimeout):
		t.Fatal("The stream sent no frame within the observation timeout.")
	}
	if reply.err != nil {
		p.ended = reply.err
		return true
	}
	switch {
	case reply.frame.GetEventAck() != nil:
		through := reply.frame.GetEventAck().GetThrough()
		if through < p.acked {
			t.Fatalf("The stream acknowledged %d after %d.", through, p.acked)
		}
		p.acked = through
		p.acks++
	case reply.frame.GetCommand().GetSetState() != nil:
		p.result(t, reply.frame.GetCommand(), linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, p.acked)
	case reply.frame.GetCommand() != nil:
		p.pending = append(p.pending, reply.frame.GetCommand())
	}
	return true
}

// send writes one frame. Connect's Send returns an error that wraps io.EOF when the server has
// already ended the stream, for example when it refused a frame before the answer to a SetState
// that it delivered again. The next step then reads the server's end, so only another error fails here.
func (p *revisionThreePeer) send(t *testing.T, frame *linkv1.OpenRequest) {
	t.Helper()
	if err := p.stream.Send(frame); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal("The scripted machine could not send its frame.")
	}
}

// heartbeat keeps the stream's watchdog fresh during a long scripted backlog.
// Only a Heartbeat refreshes it, and the real runner sends one every ten seconds.
func (p *revisionThreePeer) heartbeat(t *testing.T) {
	t.Helper()
	p.send(t, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Heartbeat{Heartbeat: &linkv1.Heartbeat{}}})
}

// sendEvent writes the next numbered event without waiting for its acknowledgement.
func (p *revisionThreePeer) sendEvent(t *testing.T, event *linkv1.Event) uint64 {
	t.Helper()
	p.written++
	event.Number = p.written
	p.send(t, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}})
	return event.Number
}

func (p *revisionThreePeer) awaitAck(t *testing.T, number uint64) {
	t.Helper()
	for p.acked < number {
		p.step(t)
		if p.ended != nil {
			t.Fatalf("The stream ended with code %s before acknowledging %d.", connect.CodeOf(p.ended), number)
		}
	}
	if p.acked != number {
		t.Fatalf("The stream acknowledged through %d. Want %d.", p.acked, number)
	}
}

// awaitNextAck waits for one more acknowledgement frame and returns its cumulative mark.
func (p *revisionThreePeer) awaitNextAck(t *testing.T) uint64 {
	t.Helper()
	for acks := p.acks; p.acks == acks; {
		p.step(t)
		if p.ended != nil {
			t.Fatalf("The stream ended with code %s before its next acknowledgement.", connect.CodeOf(p.ended))
		}
	}
	return p.acked
}

// event writes the next numbered event and requires the acknowledgement of exactly that number.
// A replayed number is acknowledged with the committed mark, so the caller replays the event at the mark.
func (p *revisionThreePeer) event(t *testing.T, event *linkv1.Event) uint64 {
	t.Helper()
	number := p.sendEvent(t, event)
	if through := p.awaitNextAck(t); through != number {
		t.Fatalf("The stream acknowledged through %d. Want %d.", through, number)
	}
	return number
}

func (p *revisionThreePeer) result(t *testing.T, command *linkv1.Command, outcome linkv1.CommandOutcome, through uint64) {
	t.Helper()
	p.send(t, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{CommandResult: &linkv1.CommandResult{
		CommandId: command.GetId(), Attempt: command.GetAttempt(), Outcome: outcome, LastEventNumber: through,
	}}})
}

func (p *revisionThreePeer) awaitCommand(t *testing.T, what string, match func(*linkv1.Command) bool) *linkv1.Command {
	t.Helper()
	return p.awaitCommandWhile(t, what, match, nil)
}

// awaitCommandWhile waits for a matching command and fails when stop closes first, for example when
// the website call that should store the command returns early.
func (p *revisionThreePeer) awaitCommandWhile(t *testing.T, what string, match func(*linkv1.Command) bool, stop <-chan struct{}) *linkv1.Command {
	t.Helper()
	for {
		for i, command := range p.pending {
			if match(command) {
				p.pending = slices.Delete(p.pending, i, i+1)
				return command
			}
		}
		if !p.stepWhile(t, stop) {
			return nil
		}
		if p.ended != nil {
			t.Fatalf("The stream ended with code %s before %s.", connect.CodeOf(p.ended), what)
		}
	}
}

// awaitCreationCommand waits for the MakeRepository of a creation call and reports an early answer of the call.
func awaitCreationCommand(t *testing.T, peer *revisionThreePeer, call *storetest.Task[revisionThreeCall[webv1.CreateRepositoryResponse]], name, what string) *linkv1.Command {
	t.Helper()
	command := peer.awaitCommandWhile(t, what, isMakeRepository(name), call.Done())
	if command == nil {
		t.Fatalf("The website answered before %s with code %s and %q.", what,
			connect.CodeOf(call.Result().err), errorMessage(call.Result().err))
	}
	return command
}

func errorMessage(err error) string {
	var status *connect.Error
	if errors.As(err, &status) {
		return status.Message()
	}
	return ""
}

// awaitRefusal reads until the stream ends. An acknowledgement first means the frame was accepted.
func (p *revisionThreePeer) awaitRefusal(t *testing.T, what string) error {
	t.Helper()
	acks := p.acks
	for p.ended == nil {
		p.step(t)
		if p.acks != acks {
			t.Fatalf("The stream acknowledged %s instead of refusing it.", what)
		}
	}
	return p.ended
}

func revisionThreeFacts(os string, root *string) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{
		Os: os, Cores: 2, AgentLimit: 64, RepositoryRoot: root,
		// From stage 2, part 12, a machine runs agents only when its sandbox works.
		Isolation: &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP,
			State: linkv1.IsolationState_ISOLATION_STATE_WORKS},
	}}}
}

// A lead needs an eligible model as well as an installed harness. The
// frame-size and readiness probes below use separate, incomplete inventories.
const revisionThreeLeadHarness = "codex"

// The generic machine signs the handshake but advertises no launch policy.
// Only peers that implement the governed start exchange opt in here.
func revisionThreeLeadLink(server *servertest.Server) linkv1connect.LinkServiceClient {
	return revisionThreeLink(server, connect.WithInterceptors(leadPolicyInterceptor{}))
}

type leadPolicyInterceptor struct{}

func (leadPolicyInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc { return next }
func (leadPolicyInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}
func (leadPolicyInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		return leadPolicyConn{next(ctx, spec)}
	}
}

type leadPolicyConn struct{ connect.StreamingClientConn }

func (c leadPolicyConn) Send(msg any) error {
	if frame, ok := msg.(*linkv1.OpenRequest); ok && frame.GetHello() != nil {
		frame.GetHello().StartAgentModelPolicyVersion = 2
	}
	return c.StreamingClientConn.Send(msg)
}

func leadObservation(t *testing.T, start *linkv1.Command) *webv1.ModelObservedSelection {
	t.Helper()
	policy := start.GetStartAgent().GetLaunchPolicy()
	if policy.GetResolutionId() == "" || policy.GetApprovedModel().GetModel().GetHarness() != revisionThreeLeadHarness || policy.GetPlacement() == nil {
		t.Fatal("The lead start did not carry the approved model and placement.")
	}
	return &webv1.ModelObservedSelection{
		ResolutionId: policy.GetResolutionId(), Selection: proto.CloneOf(policy.GetApprovedModel().GetModel()),
		Placement: proto.CloneOf(policy.GetPlacement()),
	}
}

func (p *revisionThreePeer) qualifyLead(t *testing.T, os string, root *string) {
	t.Helper()
	facts := revisionThreeFacts(os, root)
	facts.GetFacts().Isolation.NestedHarnesses = []string{revisionThreeLeadHarness}
	p.event(t, facts)
	p.awaitAck(t, p.sendEvent(t, &linkv1.Event{Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
		Harnesses: []*linkv1.Harness{{Name: revisionThreeLeadHarness, Version: proto.String("fixture-harness")}},
	}}}))
	describe := p.awaitCommand(t, "the description command", func(command *linkv1.Command) bool {
		return command.GetDescribeHarness().GetHarness() == revisionThreeLeadHarness
	})
	const model = "gpt-6.1-sol"
	p.event(t, &linkv1.Event{Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
		CommandId: describe.GetId(), Harness: revisionThreeLeadHarness,
		Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
			AdapterVersion: revisionThreeAdapter, SignedIn: true,
			Models: []*linkv1.HarnessModel{{
				Id: model, Label: "Sol", CanonicalModel: proto.String(model),
				LaunchTiers: []webv1.ModelLaunchTier{webv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD},
				Efforts:     []*linkv1.HarnessOption{{Id: "medium", Label: "Medium"}, {Id: "high", Label: "High"}},
			}},
			Modes: []*linkv1.HarnessOption{{Id: "agent", Label: "Automatic review"}},
		}},
	}}})
	p.result(t, describe, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, p.written)
	p.event(t, revisionThreeInventory())
}

func revisionThreeInventory(entries ...*linkv1.HeldAgentStart) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_AgentStarts{AgentStarts: &linkv1.AgentStarts{Starts: entries}}}
}

func revisionThreeMark(t *testing.T, observer *pgx.Conn, machineID string) uint64 {
	t.Helper()
	// A machine has no link row before its first admission.
	return uint64(storetest.Scalar[int64](t, observer,
		"SELECT COALESCE((SELECT event_mark FROM link_machines WHERE machine_id=$1), 0)", machineID))
}

func revisionThreeSavedOS(t *testing.T, observer *pgx.Conn, machineID string) string {
	t.Helper()
	raw := storetest.Scalar[[]byte](t, observer, "SELECT facts FROM machines WHERE id=$1", machineID)
	var facts linkv1.Facts
	if proto.Unmarshal(raw, &facts) != nil {
		t.Fatal("The observer could not decode the saved Facts.")
	}
	return facts.GetOs()
}

// revisionThreeReady reads the inventory bit of the machine's current connection row from a second connection.
func revisionThreeReady(t *testing.T, observer *pgx.Conn, machineID string) bool {
	t.Helper()
	return storetest.Scalar[bool](t, observer, `SELECT COALESCE(bool_or(agent_starts_received), false)
		FROM link_connections WHERE machine_id=$1`, machineID)
}

// requireStartStorage observes the combined start gate through the website without storing a lead.
// The probe names a saved repository with a usable folder on the machine and a harness that cannot lead.
// A closed gate refuses at the readiness check. An open gate lets the probe reach the harness refusal.
func requireStartStorage(t *testing.T, peer *revisionThreePeer, projects lgtmv1connect.ProjectServiceClient, repositoryID string, open bool, what string) {
	t.Helper()
	_, err := createFirstProject(t, peer, projects, &webv1.CreateProjectRequest{
		RunnerId: peer.machine.ID, RepositoryId: repositoryID, Goal: revisionThreeGoal, Harness: revisionThreeProbeHarness,
	}, "fixture-start-gate-"+revisionThreeID(t))
	if !open {
		requireRevisionThreeStatus(t, err, connect.CodeUnavailable, sentenceCheckingAgents, what)
		return
	}
	if message := errorMessage(err); connect.CodeOf(err) != connect.CodeFailedPrecondition ||
		message != sentenceHarnessCannotLead && message != sentenceChoiceUnavailable {
		t.Fatalf("%s did not pass the start gate to the harness refusal. Received code %s and %q.", what, connect.CodeOf(err), message)
	}
}

// createFirstProject creates a work project of a repository that has no commit. Before such a project the server looks
// at the folder once more, and the scripted machine answers as every runner does: the folder is still empty.
func createFirstProject(t *testing.T, peer *revisionThreePeer, projects lgtmv1connect.ProjectServiceClient,
	request *webv1.CreateProjectRequest, key string) (*connect.Response[webv1.CreateProjectResponse], error) {
	t.Helper()
	call := beginRevisionThreeCall(t, func(ctx context.Context) (*connect.Response[webv1.CreateProjectResponse], error) {
		return projects.CreateProject(ctx, keyedRequest(request, key))
	})
	look := peer.awaitCommandWhile(t, "the look at the folder", func(command *linkv1.Command) bool {
		return command.GetLookAtFolder() != nil
	}, call.Done())
	if look != nil {
		folder := look.GetLookAtFolder().GetPath()
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_FolderSeen{FolderSeen: &linkv1.FolderSeen{
			OperationId: look.GetLookAtFolder().GetOperationId(), CommandId: look.GetId(),
			Result: &linkv1.FolderSeen_Facts{Facts: &linkv1.FolderFacts{
				ResolvedPath: folder, Name: path.Base(folder), MainBranch: "main", CheckedOutBranch: proto.String("main"), Clean: true,
			}},
		}}})
		peer.result(t, look, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.written)
	}
	result := call.Wait(t)
	return result.reply, result.err
}

// createProbeRepository creates a repository whose folder on the machine stays free for start probes.
func createProbeRepository(t *testing.T, peer *revisionThreePeer, projects lgtmv1connect.ProjectServiceClient, machineID, root, name string) string {
	t.Helper()
	creation := beginRepositoryCreation(t, projects, machineID, name, "fixture-probe-repository-"+name)
	command := awaitCreationCommand(t, peer, creation, name, "the probe creation command")
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_RepositoryMade{RepositoryMade: &linkv1.RepositoryMade{
		OperationId: command.GetMakeRepository().GetOperationId(), CommandId: command.GetId(),
		Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
			ResolvedPath: root + "/" + name, Name: name, MainBranch: "main", CheckedOutBranch: proto.String("main"), Clean: true,
		}},
	}}})
	peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.written)
	created := creation.Wait(t)
	if created.err != nil || created.reply.Msg.GetRepository().GetId() == "" {
		t.Fatalf("The probe repository was not created. Received code %s.", connect.CodeOf(created.err))
	}
	return created.reply.Msg.GetRepository().GetId()
}

type revisionThreeCall[T any] struct {
	reply *connect.Response[T]
	err   error
}

// beginRevisionThreeCall runs a website call that can wait for the machine. Cleanup cancels it before joining.
func beginRevisionThreeCall[T any](t *testing.T, call func(context.Context) (*connect.Response[T], error)) *storetest.Task[revisionThreeCall[T]] {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	task := storetest.Start(t, func() revisionThreeCall[T] {
		reply, err := call(ctx)
		return revisionThreeCall[T]{reply: reply, err: err}
	})
	t.Cleanup(cancel)
	return task
}

// endFirstStart makes an approved machine ready. These peers report facts but no harnesses.
func endFirstStart(t *testing.T, observer *pgx.Conn, machineID string) {
	t.Helper()
	storetest.Exec(t, observer, "UPDATE machines SET ready_at = clock_timestamp() WHERE id = $1", machineID)
}

func beginRepositoryCreation(t *testing.T, projects lgtmv1connect.ProjectServiceClient, machineID, name, key string) *storetest.Task[revisionThreeCall[webv1.CreateRepositoryResponse]] {
	t.Helper()
	return beginRevisionThreeCall(t, func(ctx context.Context) (*connect.Response[webv1.CreateRepositoryResponse], error) {
		return projects.CreateRepository(ctx, keyedRequest(&webv1.CreateRepositoryRequest{RunnerId: machineID, Name: name}, key))
	})
}

func isMakeRepository(name string) func(*linkv1.Command) bool {
	return func(command *linkv1.Command) bool { return command.GetMakeRepository().GetName() == name }
}

func revisionThreeCommandCount(t *testing.T, observer *pgx.Conn, machineID, action string) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, observer, "SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action=$2", machineID, action)
}

func revisionThreeStoredCommand(t *testing.T, observer *pgx.Conn, id string) *linkv1.Command {
	t.Helper()
	raw := storetest.Scalar[[]byte](t, observer, "SELECT payload FROM link_commands WHERE id=$1", id)
	stored := new(linkv1.Command)
	if proto.Unmarshal(raw, stored) != nil {
		t.Fatal("The observer could not decode the stored command payload.")
	}
	return stored
}

func revisionThreeFeedHead(t *testing.T, observer *pgx.Conn) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, observer, "SELECT COALESCE(max(position), 0) FROM feed")
}

func TestServerLinkRevisionThreeWiring(t *testing.T) {
	t.Parallel()
	t.Run("SignedWelcome", testRevisionThreeSignedWelcome)
	t.Run("CleanupDeferredCreationAndRestart", testRevisionThreeAssembledInventory)
}

func TestServerLinkRevisionThreeRequiresLeadPolicy(t *testing.T) {
	t.Parallel()
	server := servertest.Start(t, servertest.Options{Password: revisionThreePassword})
	machine, clients := joinFixtureWiringMachine(t, server)
	approveFixtureWiringMachine(t, clients, machine.ID)
	observer := fixtureLinkObserver(t, server)
	projects := lgtmv1connect.NewProjectServiceClient(revisionThreeWebClient(t, server), server.URL)

	// A complete inventory and a working nested sandbox cannot substitute
	// for a runner that supports the launch policy in its signed handshake.
	peer := connectRevisionThree(t, server.Link(), machine, 0)
	root := revisionThreeRoot
	peer.qualifyLead(t, "Legacy peer", &root)
	repository := createProbeRepository(t, peer, projects, machine.ID, root, "legacy-peer")
	_, err := projects.CreateProject(t.Context(), keyedRequest(&webv1.CreateProjectRequest{
		RunnerId: machine.ID, RepositoryId: repository, Goal: revisionThreeGoal, Harness: revisionThreeLeadHarness,
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
	}, "fixture-legacy-lead"))
	requireRevisionThreeStatus(t, err, connect.CodeFailedPrecondition, sentenceChoiceUnavailable, "The unsupported launch")
	if storetest.Scalar[bool](t, observer, `SELECT EXISTS (SELECT FROM projects) OR EXISTS (SELECT FROM agents)
		OR EXISTS (SELECT FROM link_commands WHERE action='start_agent')`) {
		t.Fatal("A runner without launch policy support received partial launch work.")
	}
}

// testRevisionThreeSignedWelcome runs today. It is red at the base only because the server speaks revision 2.
func testRevisionThreeSignedWelcome(t *testing.T) {
	t.Parallel()
	server := servertest.Start(t, servertest.Options{Password: revisionThreePassword})
	machine, clients := joinFixtureWiringMachine(t, server)
	observer := fixtureLinkObserver(t, server)
	peer := connectRevisionThree(t, server.Link(), machine, 0)
	if peer.welcome.GetState().GetApproval() != linkv1.Approval_APPROVAL_WAITING {
		t.Fatal("A newly joined machine did not receive the waiting state in its Welcome.")
	}
	approveFixtureWiringMachine(t, clients, machine.ID)
	peer.event(t, revisionThreeFacts("Revision three welcome", nil))
	if revisionThreeMark(t, observer, machine.ID) != 1 || revisionThreeSavedOS(t, observer, machine.ID) != "Revision three welcome" {
		t.Fatal("The revision 3 stream did not commit its first report and mark.")
	}
}

func testRevisionThreeAssembledInventory(t *testing.T) {
	t.Parallel()
	var faultAt, holdAckAt atomic.Uint64
	ackHeld := make(chan uint64, 1)
	ackRelease, releaseAck := storetest.Signal(t)
	server := servertest.Start(t, servertest.Options{
		Password: revisionThreePassword,
		LinkSeams: servertest.LinkSeams{
			BeforeEventCommit: func(_ context.Context, _ string, number uint64) error {
				if number != 0 && faultAt.CompareAndSwap(number, 0) {
					return errors.New("The fixture failed the applying write after report handling.")
				}
				return nil
			},
			BeforeEventAck: func(ctx context.Context, _ string, number uint64) {
				if number == 0 || !holdAckAt.CompareAndSwap(number, 0) {
					return
				}
				ackHeld <- number
				select {
				case <-ctx.Done():
				case <-ackRelease:
				}
			},
		},
	})
	machine, clients := joinFixtureWiringMachine(t, server)
	approveFixtureWiringMachine(t, clients, machine.ID)
	observer := fixtureLinkObserver(t, server)
	endFirstStart(t, observer, machine.ID)
	web := revisionThreeWebClient(t, server)
	projects := lgtmv1connect.NewProjectServiceClient(web, server.URL)

	root := revisionThreeRoot
	peer := connectRevisionThree(t, server.Link(), machine, 0)
	peer.event(t, revisionThreeFacts("Assembled inventory", &root))
	probe := createProbeRepository(t, peer, projects, machine.ID, root, "start-probe")
	const name = "deferred-creation"
	creation := beginRepositoryCreation(t, projects, machine.ID, name, "fixture-deferred-creation")
	command := awaitCreationCommand(t, peer, creation, name, "the creation command")
	operation := command.GetMakeRepository().GetOperationId()
	if command.GetMakeRepository().GetExpectedRoot() != root {
		t.Fatal("The creation command did not carry the current approved root.")
	}
	storetest.Poll(t, "the creation command persisting its handoff", func() bool {
		return storetest.Scalar[bool](t, observer, "SELECT dispatched FROM link_commands WHERE id=$1", command.GetId())
	})
	base := peer.written
	peer.close()

	// The runner returns with a history file that lost every event, as after a restore of the runner.
	previousRun := machine.RunID
	restored := *machine
	restored.RunID = revisionThreeID(t)
	restored.FirstEventNumber, restored.AcknowledgedEventNumber, restored.LastEventNumber = 1, 0, 0
	peer = connectRevisionThree(t, server.Link(), &restored, base)
	if !storetest.Scalar[bool](t, observer, `SELECT EXISTS (
		SELECT FROM folder_operations o JOIN link_commands c ON c.id=o.command_id
		WHERE o.id=$1 AND c.outcome='history_restored' AND o.state='open' AND o.deferred_outcome='history_restored')`, operation) {
		t.Fatal("The reset did not keep the handed-over creation open with its deferred outcome.")
	}
	select {
	case <-creation.Done():
		t.Fatal("The creation call returned before the fresh inventory resolved the deferred outcome.")
	default:
	}

	held := &linkv1.HeldAgentStart{
		AgentId: revisionThreeID(t), StartId: revisionThreeID(t), RunId: previousRun, ProcessAlive: true,
	}
	requireNoOwnerEffects := func(what string) {
		t.Helper()
		if !storetest.Scalar[bool](t, observer, `SELECT
			NOT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id=$1)
			AND NOT EXISTS (SELECT FROM link_commands WHERE machine_id=$1 AND action='stop_agent')
			AND EXISTS (SELECT FROM folder_operations WHERE id=$2 AND state='open' AND deferred_outcome='history_restored')`,
			machine.ID, operation) {
			t.Fatalf("%s committed an Agents or Projects effect.", what)
		}
	}

	// A failed applying write commits neither owner's effect, the mark nor the gate.
	faultAt.Store(base + 1)
	peer.sendEvent(t, revisionThreeInventory(held))
	if code := connect.CodeOf(peer.awaitRefusal(t, "the faulted inventory")); code != connect.CodeUnavailable {
		t.Fatalf("The faulted inventory ended the stream with %s. Want unavailable.", code)
	}
	if revisionThreeMark(t, observer, machine.ID) != base || revisionThreeReady(t, observer, machine.ID) {
		t.Fatal("The faulted inventory advanced the mark or opened the start gate.")
	}
	requireNoOwnerEffects("The faulted inventory")

	// The runner still holds the unacknowledged inventory. Its replay is at the saved cutoff and is not fresh.
	restored.AcknowledgedEventNumber, restored.LastEventNumber = base, base+1
	peer = connectRevisionThree(t, server.Link(), &restored, base)
	peer.event(t, revisionThreeInventory(held))
	if revisionThreeMark(t, observer, machine.ID) != base+1 || revisionThreeReady(t, observer, machine.ID) {
		t.Fatal("The retained inventory did not advance the mark alone.")
	}
	requireNoOwnerEffects("The retained inventory")
	requireStartStorage(t, peer, projects, probe, false, "A start before fresh inventory")

	fresh := peer.event(t, revisionThreeInventory(held))
	var cleanupID string
	err := observer.QueryRow(t.Context(), `SELECT command_id FROM agent_stop_intents
		WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3 AND unknown_start`,
		machine.ID, held.GetAgentId(), held.GetStartId()).Scan(&cleanupID)
	if err != nil || cleanupID == "" {
		t.Fatal("The fresh inventory did not store a durable cleanup intent with its command for the unknown hold.")
	}
	stored := revisionThreeStoredCommand(t, observer, cleanupID)
	if stored.GetStopAgent().GetAgentId() != held.GetAgentId() || stored.GetStopAgent().GetStartId() != held.GetStartId() ||
		revisionThreeCommandCount(t, observer, machine.ID, "stop_agent") != 1 {
		t.Fatal("The fresh inventory did not store exactly one cleanup StopAgent for the exact unknown hold.")
	}
	if revisionThreeMark(t, observer, machine.ID) != fresh || !revisionThreeReady(t, observer, machine.ID) {
		t.Fatal("The fresh inventory did not commit its mark and readiness with the owner effects.")
	}
	if !storetest.Scalar[bool](t, observer, `SELECT EXISTS (
		SELECT FROM folder_operations o JOIN link_commands c ON c.id=o.command_id
		WHERE o.id=$1 AND o.state='unknown' AND o.failure='unknown' AND o.deferred_outcome IS NULL
			AND c.outcome='history_restored')`, operation) {
		t.Fatal("The fresh inventory did not resolve the deferred creation as unknown with its ledger outcome intact.")
	}
	resolved := creation.Wait(t)
	requireRevisionThreeStatus(t, resolved.err, connect.CodeDeadlineExceeded, sentenceOutcomeUnknown, "The deferred creation call")

	// The storage gate stays closed until the runner confirms the exact cleanup.
	requireStartStorage(t, peer, projects, probe, false, "A start with cleanup pending")
	stop := peer.awaitCommand(t, "the cleanup command", func(command *linkv1.Command) bool { return command.GetId() == cleanupID })
	if !proto.Equal(stop.GetStopAgent(), stored.GetStopAgent()) {
		t.Fatal("The delivered cleanup command differs from the stored one.")
	}
	peer.result(t, stop, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.written)
	storetest.Poll(t, "the cleanup command settling", func() bool {
		return storetest.Scalar[bool](t, observer, "SELECT outcome IS NOT DISTINCT FROM 'done' FROM link_commands WHERE id=$1", cleanupID)
	})
	requireStartStorage(t, peer, projects, probe, false, "A start after a done cleanup result without confirmation")
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
		AgentId: held.GetAgentId(), StartId: held.GetStartId(), RunId: restored.RunID,
		Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
	}}})
	if storetest.Scalar[bool](t, observer, "SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id=$1)", machine.ID) {
		t.Fatal("The matching AgentEnded did not clear the cleanup intent.")
	}
	requireStartStorage(t, peer, projects, probe, true, "A start after confirmed cleanup")

	// A later acknowledgement is lost with a server restart. The successor needs its own fresh report.
	holdAckAt.Store(peer.written + 1)
	extra := peer.sendEvent(t, revisionThreeInventory())
	if storetest.Receive(t, "the held acknowledgement", ackHeld) != extra || revisionThreeMark(t, observer, machine.ID) != extra {
		t.Fatal("The extra inventory did not commit before its acknowledgement was held.")
	}
	peer.close()
	server.Restart(t)
	releaseAck()
	restored.AcknowledgedEventNumber, restored.LastEventNumber = extra-1, extra
	peer = connectRevisionThree(t, server.Link(), &restored, extra)
	peer.written = extra - 1
	peer.event(t, revisionThreeInventory())
	if revisionThreeReady(t, observer, machine.ID) {
		t.Fatal("A replayed inventory opened the gate of the successor stream after restart.")
	}
	requireStartStorage(t, peer, projects, probe, false, "A start after restart before fresh inventory")
	peer.event(t, revisionThreeInventory())
	if !revisionThreeReady(t, observer, machine.ID) {
		t.Fatal("The successor's fresh inventory did not open its gate.")
	}
	requireStartStorage(t, peer, projects, probe, true, "A start after the successor's fresh inventory")
}

func TestServerLinkRevisionThreeRepositoryRoot(t *testing.T) {
	t.Parallel()
	t.Run("FreshRootToCommandAndRefusals", testRevisionThreeRootToCommand)
	t.Run("KeyedReplayAfterRootLoss", testRevisionThreeRootReplay)
}

// testRevisionThreeRootToCommand runs today against the real Machines writer and Projects reader.
func testRevisionThreeRootToCommand(t *testing.T) {
	t.Parallel()
	server := servertest.Start(t, servertest.Options{Password: revisionThreePassword})
	machine, clients := joinFixtureWiringMachine(t, server)
	observer := fixtureLinkObserver(t, server)
	projects := lgtmv1connect.NewProjectServiceClient(revisionThreeWebClient(t, server), server.URL)
	root := revisionThreeRoot
	count := func() int64 { return revisionThreeCommandCount(t, observer, machine.ID, "make_repository") }
	refused := func(name, what string) {
		t.Helper()
		before := count()
		_, err := projects.CreateRepository(t.Context(), keyedRequest(&webv1.CreateRepositoryRequest{
			RunnerId: machine.ID, Name: name,
		}, "fixture-root-"+revisionThreeID(t)))
		requireRevisionThreeStatus(t, err, connect.CodeFailedPrecondition, sentencePathUnusable, what)
		if count() != before {
			t.Fatalf("%s stored a creation command.", what)
		}
	}
	created := func(peer *revisionThreePeer, name, what string) {
		t.Helper()
		before := count()
		call := beginRepositoryCreation(t, projects, machine.ID, name, "fixture-root-"+revisionThreeID(t))
		command := awaitCreationCommand(t, peer, call, name, what)
		stored := revisionThreeStoredCommand(t, observer, command.GetId())
		if command.GetMakeRepository().GetExpectedRoot() != root || stored.GetMakeRepository().GetExpectedRoot() != root ||
			stored.GetMakeRepository().GetOperationId() != command.GetMakeRepository().GetOperationId() || count() != before+1 {
			t.Fatalf("%s did not store and deliver one command with the current root.", what)
		}
		if !storetest.Scalar[bool](t, observer, `SELECT EXISTS (SELECT FROM folder_operations
			WHERE id=$1 AND command_id=$2 AND kind='create' AND state='open' AND expected_root=$3 AND requested_name=$4)`,
			command.GetMakeRepository().GetOperationId(), command.GetId(), root, name) {
			t.Fatalf("%s did not save the operation with the root it sent.", what)
		}
	}

	peer := connectRevisionThree(t, server.Link(), machine, 0)
	// Facts from a waiting machine keep their ordinary handling and withhold the root.
	peer.event(t, revisionThreeFacts("Root fixture", &root))
	approveFixtureWiringMachine(t, clients, machine.ID)
	endFirstStart(t, observer, machine.ID)
	refused("waiting-root", "A creation after a root reported while waiting")

	peer.event(t, revisionThreeFacts("Root fixture", &root))
	created(peer, "fresh-root", "A creation after fresh approved Facts")
	invalid := "relative/repositories"
	peer.event(t, revisionThreeFacts("Root fixture", &invalid))
	refused("invalid-root", "A creation after an invalid replacement root")
	peer.event(t, revisionThreeFacts("Root fixture", &root))
	created(peer, "restored-root", "A creation after the root returned")
	peer.event(t, revisionThreeFacts("Root fixture", nil))
	refused("absent-root", "A creation after fresh Facts without a root")
	if revisionThreeSavedOS(t, observer, machine.ID) != "Root fixture" {
		t.Fatal("Withholding the root changed the ordinary Facts handling.")
	}

	// The last acknowledgement is lost with the stream. The successor replays the retained Facts
	// at its cutoff and needs its own fresh Facts.
	retained := peer.event(t, revisionThreeFacts("Root fixture", &root))
	peer.close()
	machine.AcknowledgedEventNumber, machine.LastEventNumber = retained-1, retained
	peer = connectRevisionThree(t, server.Link(), machine, retained)
	peer.written = retained - 1
	peer.event(t, revisionThreeFacts("Root fixture", &root))
	refused("retained-root", "A creation after retained Facts on a successor stream")
	peer.event(t, revisionThreeFacts("Root fixture", &root))
	created(peer, "successor-root", "A creation after the successor's fresh Facts")
}

func testRevisionThreeRootReplay(t *testing.T) {
	t.Parallel()
	server := servertest.Start(t, servertest.Options{Password: revisionThreePassword})
	machine, clients := joinFixtureWiringMachine(t, server)
	approveFixtureWiringMachine(t, clients, machine.ID)
	observer := fixtureLinkObserver(t, server)
	endFirstStart(t, observer, machine.ID)
	projects := lgtmv1connect.NewProjectServiceClient(revisionThreeWebClient(t, server), server.URL)
	root := revisionThreeRoot
	peer := connectRevisionThree(t, server.Link(), machine, 0)
	peer.event(t, revisionThreeFacts("Root replay", &root))

	const name, key = "replayed-root", "fixture-root-replay"
	creation := beginRepositoryCreation(t, projects, machine.ID, name, key)
	command := awaitCreationCommand(t, peer, creation, name, "the creation command")
	facts := &linkv1.FolderFacts{ResolvedPath: root + "/" + name, Name: name, MainBranch: "main",
		CheckedOutBranch: proto.String("main"), Clean: true}
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_RepositoryMade{RepositoryMade: &linkv1.RepositoryMade{
		OperationId: command.GetMakeRepository().GetOperationId(), CommandId: command.GetId(),
		Result: &linkv1.RepositoryMade_Facts{Facts: facts},
	}}})
	peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.written)
	reply := creation.Wait(t)
	if reply.err != nil || reply.reply.Msg.GetRepository().GetId() == "" ||
		reply.reply.Msg.GetFolder().GetResolvedPath() != facts.GetResolvedPath() {
		t.Fatal("The correlated creation report did not return the saved repository and folder.")
	}

	peer.event(t, revisionThreeFacts("Root replay", nil))
	_, err := projects.CreateRepository(t.Context(), keyedRequest(&webv1.CreateRepositoryRequest{
		RunnerId: machine.ID, Name: "after-root-loss",
	}, "fixture-root-loss"))
	requireRevisionThreeStatus(t, err, connect.CodeFailedPrecondition, sentencePathUnusable, "A fresh creation without a root")
	replayed, err := projects.CreateRepository(t.Context(), keyedRequest(&webv1.CreateRepositoryRequest{
		RunnerId: machine.ID, Name: name,
	}, key))
	if err != nil || replayed == nil || !proto.Equal(replayed.Msg, reply.reply.Msg) ||
		revisionThreeCommandCount(t, observer, machine.ID, "make_repository") != 1 {
		t.Fatal("Replaying the first key after the root became unavailable did not recover the same operation.")
	}
}

// revisionThreeWire replaces the encoded request of chosen event numbers with raw bytes.
type revisionThreeWire map[uint64][]byte

func (revisionThreeWire) Name() string { return "proto" }

func (c revisionThreeWire) Marshal(message any) ([]byte, error) {
	if request, ok := message.(*linkv1.OpenRequest); ok && request.GetEvent() != nil {
		if wire, ok := c[request.GetEvent().GetNumber()]; ok {
			// The runner's envelope writer can return the output buffer to its pool.
			return bytes.Clone(wire), nil
		}
	}
	return proto.Marshal(message.(proto.Message))
}

func (revisionThreeWire) Unmarshal(data []byte, message any) error {
	return proto.Unmarshal(data, message.(proto.Message))
}

func revisionThreeField(field protowire.Number, payload []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, field, protowire.BytesType), payload)
}

func revisionThreeMarshal(t *testing.T, message proto.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(message)
	if err != nil {
		t.Fatal("The fixture could not encode its message.")
	}
	return raw
}

// padRevisionThree appends an unknown field so that raw reaches exactly size bytes. The filler is
// zero bytes, or random bytes for a frame that must not compress.
func padRevisionThree(t *testing.T, raw []byte, size int, random bool) []byte {
	t.Helper()
	for payload := size - len(raw) - 2; payload >= 0; payload-- {
		filler := make([]byte, payload)
		if random {
			_, _ = rand.Read(filler)
		}
		if padded := append(slices.Clone(raw), revisionThreeField(revisionThreePadField, filler)...); len(padded) == size {
			return padded
		} else if len(padded) < size {
			break
		}
	}
	t.Fatalf("The fixture could not pad a message to %d bytes.", size)
	return nil
}

// padRevisionThreeEvent numbers an event and pads it with an unknown field to exactly size encoded bytes.
func padRevisionThreeEvent(t *testing.T, number uint64, event *linkv1.Event, size int) *linkv1.Event {
	t.Helper()
	event.Number = number
	raw := revisionThreeMarshal(t, event)
	padded := new(linkv1.Event)
	if err := proto.Unmarshal(padRevisionThree(t, raw, size, false), padded); err != nil || proto.Size(padded) != size {
		t.Fatal("The padded event did not reach the requested encoded size.")
	}
	return padded
}

func revisionThreeOpenField(name protoreflect.Name) protowire.Number {
	return protowire.Number((&linkv1.OpenRequest{}).ProtoReflect().Descriptor().Fields().ByName(name).Number())
}

func revisionThreeEventField(name protoreflect.Name) protowire.Number {
	return protowire.Number((&linkv1.Event{}).ProtoReflect().Descriptor().Fields().ByName(name).Number())
}

func revisionThreeDescribedField(name protoreflect.Name) protowire.Number {
	return protowire.Number((&linkv1.HarnessDescribed{}).ProtoReflect().Descriptor().Fields().ByName(name).Number())
}

func gzipSize(t *testing.T, raw []byte) int {
	t.Helper()
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw); err != nil || writer.Close() != nil {
		t.Fatal("The fixture could not compress its frame.")
	}
	return compressed.Len()
}

func TestSprintFiveLinkFrameBudgets(t *testing.T) {
	t.Parallel()
	t.Run("OuterLimits", parallelCase(testRevisionThreeOuterLimits))
	t.Run("InnerLimits", parallelCase(testRevisionThreeInnerLimits))
	t.Run("InventoryAtInnerLimit", parallelCase(testRevisionThreeInventoryBudget))
	t.Run("DescriptionAtLimit", parallelCase(testRevisionThreeDescriptionBudget))
}

type revisionThreeFrameFixture struct {
	server   *servertest.Server
	machine  *machinetest.Machine
	observer *pgx.Conn
	projects lgtmv1connect.ProjectServiceClient
}

func startRevisionThreeFrames(t *testing.T) *revisionThreeFrameFixture {
	t.Helper()
	server := servertest.Start(t, servertest.Options{Password: revisionThreePassword})
	machine, clients := joinFixtureWiringMachine(t, server)
	approveFixtureWiringMachine(t, clients, machine.ID)
	return &revisionThreeFrameFixture{
		server: server, machine: machine, observer: fixtureLinkObserver(t, server),
		projects: lgtmv1connect.NewProjectServiceClient(revisionThreeWebClient(t, server), server.URL),
	}
}

// redial opens a stream whose runner retains nothing beyond the committed mark.
func (f *revisionThreeFrameFixture) redial(t *testing.T, options ...connect.ClientOption) *revisionThreePeer {
	t.Helper()
	mark := revisionThreeMark(t, f.observer, f.machine.ID)
	f.machine.AcknowledgedEventNumber, f.machine.LastEventNumber = mark, mark
	return connectRevisionThree(t, revisionThreeLink(f.server, options...), f.machine, mark)
}

// requireApplied checks the mark and the saved Facts after a probe.
func (f *revisionThreeFrameFixture) requireApplied(t *testing.T, mark uint64, os, what string) {
	t.Helper()
	if got := revisionThreeMark(t, f.observer, f.machine.ID); got != mark {
		t.Errorf("%s left mark %d. Want %d.", what, got, mark)
	}
	if got := revisionThreeSavedOS(t, f.observer, f.machine.ID); got != os {
		t.Errorf("%s left the saved Facts of %q. Want %q.", what, got, os)
	}
}

// outerFrame builds an OpenRequest whose Facts event is small and whose unknown wrapper filler reaches size.
func outerFrame(t *testing.T, number uint64, os string, size int, random bool) []byte {
	t.Helper()
	event := revisionThreeFacts(os, nil)
	event.Number = number
	raw := revisionThreeMarshal(t, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}})
	return padRevisionThree(t, raw, size, random)
}

func testRevisionThreeOuterLimits(t *testing.T) {
	f := startRevisionThreeFrames(t)
	peer := f.redial(t)
	peer.event(t, revisionThreeFacts("Outer baseline", nil))
	base := peer.written

	// The uncompressed exact limit is accepted. The wire and decoded sizes are equal.
	exact := outerFrame(t, base+1, "Outer exact", revisionThreeOuterBudget, false)
	peer.close()
	peer = f.redial(t, connect.WithCodec(revisionThreeWire{base + 1: exact}))
	peer.event(t, revisionThreeFacts("unused", nil))
	f.requireApplied(t, base+1, "Outer exact", "The exact outer frame")

	// A compressed frame whose decoded size fits but whose wire size is above the limit is refused by the transport.
	wireOver := outerFrame(t, base+2, "Outer wire over", revisionThreeOuterBudget, true)
	if gzipSize(t, wireOver) <= revisionThreeOuterBudget+8 {
		t.Fatal("The random filler compressed below the outer wire limit.")
	}
	peer.close()
	peer = f.redial(t, connect.WithCodec(revisionThreeWire{base + 2: wireOver}), connect.WithSendGzip())
	peer.sendEvent(t, revisionThreeFacts("unused", nil))
	// The transport frame limit and the Connect read limit both refuse this envelope with the same answer.
	requireRevisionThreeStatus(t, peer.awaitRefusal(t, "the frame above the wire limit"),
		connect.CodeInvalidArgument, sentenceLinkMessageBroken, "The frame above the wire limit")
	f.requireApplied(t, base+1, "Outer exact", "The frame above the wire limit")

	// A compressible frame decoded at the limit is accepted. One byte more is refused after decompression.
	decodedExact := outerFrame(t, base+2, "Outer decoded exact", revisionThreeOuterBudget, false)
	decodedOver := outerFrame(t, base+3, "Outer decoded over", revisionThreeOuterBudget+1, false)
	if gzipSize(t, decodedOver) >= revisionThreeOuterBudget/8 {
		t.Fatal("The zero filler did not compress far below the outer wire limit.")
	}
	peer.close()
	peer = f.redial(t, connect.WithCodec(revisionThreeWire{base + 2: decodedExact, base + 3: decodedOver}), connect.WithSendGzip())
	peer.event(t, revisionThreeFacts("unused", nil))
	f.requireApplied(t, base+2, "Outer decoded exact", "The compressed frame decoded at the limit")
	peer.sendEvent(t, revisionThreeFacts("unused", nil))
	err := peer.awaitRefusal(t, "the frame decoded above the limit")
	requireRevisionThreeStatus(t, err, connect.CodeInvalidArgument, sentenceLinkMessageBroken, "The frame decoded above the limit")
	f.requireApplied(t, base+2, "Outer decoded exact", "The frame decoded above the limit")
}

func testRevisionThreeInnerLimits(t *testing.T) {
	f := startRevisionThreeFrames(t)
	wire := revisionThreeWire{}
	peer := f.redial(t, connect.WithCodec(wire))
	peer.event(t, revisionThreeFacts("Inner baseline", nil))
	base := peer.written

	exact := padRevisionThreeEvent(t, base+1, revisionThreeFacts("Inner exact", nil), revisionThreeInnerBudget)
	over := padRevisionThreeEvent(t, base+2, revisionThreeFacts("Inner over", nil), revisionThreeInnerBudget+1)
	eventField := revisionThreeOpenField("event")
	heartbeatField := revisionThreeOpenField("heartbeat")
	numberField := revisionThreeEventField("number")
	// Repeated values of the singular number field disappear when the event is decoded.
	redundant := func(number uint64) []byte {
		var raw []byte
		for len(raw) < revisionThreeInnerBudget {
			raw = protowire.AppendVarint(protowire.AppendTag(raw, numberField, protowire.VarintType), number)
		}
		return raw
	}
	merged := revisionThreeFacts("Inner merged", nil)
	merged.Number = base + 3
	// An unknown wrapper field between the two occurrences does not end the merge.
	mergedWire := append(revisionThreeField(eventField, redundant(base+3)), revisionThreeField(revisionThreePadField, nil)...)
	mergedWire = append(mergedWire, revisionThreeField(eventField, revisionThreeMarshal(t, merged))...)
	reset := revisionThreeFacts("Inner reset", nil)
	reset.Number = base + 4
	// A different recognized wrapper arm discards the earlier event occurrence.
	resetWire := append(revisionThreeField(eventField, redundant(base+4)), revisionThreeField(heartbeatField, nil)...)
	resetWire = append(resetWire, revisionThreeField(eventField, revisionThreeMarshal(t, reset))...)
	for _, sample := range []struct {
		wire  []byte
		event *linkv1.Event
	}{{mergedWire, merged}, {resetWire, reset}} {
		var decoded linkv1.OpenRequest
		if proto.Unmarshal(sample.wire, &decoded) != nil || !proto.Equal(decoded.GetEvent(), sample.event) ||
			proto.Size(sample.event) >= revisionThreeInnerBudget || len(sample.wire) >= revisionThreeOuterBudget {
			t.Fatal("The merged wire fixture did not decode to its small numbered event.")
		}
	}
	wire[base+3], wire[base+4] = mergedWire, resetWire

	peer.event(t, exact)
	f.requireApplied(t, base+1, "Inner exact", "The event at the inner limit")
	peer.event(t, over)
	f.requireApplied(t, base+2, "Inner exact", "The event one byte over the inner limit")
	peer.event(t, revisionThreeFacts("unused", nil))
	f.requireApplied(t, base+3, "Inner exact", "The received event that merges smaller")
	peer.event(t, revisionThreeFacts("unused", nil))
	f.requireApplied(t, base+4, "Inner reset", "The event after an intervening wrapper arm")
	// A repeat of the consumed oversize returns the committed mark without its effect.
	peer.written = base + 1
	peer.sendEvent(t, over)
	if through := peer.awaitNextAck(t); through != base+4 {
		t.Fatalf("The repeated oversize was acknowledged through %d. Want the committed mark %d.", through, base+4)
	}
	f.requireApplied(t, base+4, "Inner reset", "A repeat of the consumed oversize")
}

func testRevisionThreeInventoryBudget(t *testing.T) {
	f := startRevisionThreeFrames(t)
	endFirstStart(t, f.observer, f.machine.ID)
	peer := f.redial(t)
	root := revisionThreeRoot
	peer.event(t, revisionThreeFacts("Inventory budget", &root))
	probe := createProbeRepository(t, peer, f.projects, f.machine.ID, root, "inventory-probe")
	// The oversized fresh inventory is consumed and cannot open readiness. The exact one opens it.
	over := peer.event(t, padRevisionThreeEvent(t, peer.written+1, revisionThreeInventory(), agentcapacity.InventoryEventBytes+1))
	if revisionThreeMark(t, f.observer, f.machine.ID) != over || revisionThreeReady(t, f.observer, f.machine.ID) {
		t.Fatal("The oversized inventory did not advance the mark alone.")
	}
	requireStartStorage(t, peer, f.projects, probe, false, "A start after the oversized inventory")
	exact := peer.event(t, padRevisionThreeEvent(t, peer.written+1, revisionThreeInventory(), agentcapacity.InventoryEventBytes))
	if revisionThreeMark(t, f.observer, f.machine.ID) != exact || !revisionThreeReady(t, f.observer, f.machine.ID) {
		t.Fatal("The inventory at the inner limit did not open readiness.")
	}
	requireStartStorage(t, peer, f.projects, probe, true, "A start after the inventory at the inner limit")
}

// revisionThreeDescribed encodes a correlated description report whose description field occurs once per
// element of descriptions, in order. An unknown filler makes the enclosing report larger than its description.
func revisionThreeDescribed(t *testing.T, commandID string, descriptions ...[]byte) []byte {
	t.Helper()
	report := revisionThreeMarshal(t, &linkv1.HarnessDescribed{CommandId: commandID, Harness: revisionThreeHarness})
	received := 0
	for _, description := range descriptions {
		report = append(report, revisionThreeField(revisionThreeDescribedField("description"), description)...)
		received += len(description)
	}
	return padRevisionThree(t, report, received+4096, false)
}

// revisionThreeDescriptionBytes encodes a usable description with cut set at exactly size bytes.
func revisionThreeDescriptionBytes(t *testing.T, adapter string, size int) []byte {
	t.Helper()
	description := revisionThreeMarshal(t, &linkv1.HarnessDescription{
		AdapterVersion: adapter, SignedIn: true, Cut: true,
		Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "Auto"}},
	})
	return padRevisionThree(t, description, size, false)
}

func testRevisionThreeDescriptionBudget(t *testing.T) {
	f := startRevisionThreeFrames(t)
	wire := revisionThreeWire{}
	peer := f.redial(t, connect.WithCodec(wire))
	peer.event(t, revisionThreeFacts("Description budget", nil))
	version := "fixture-harness"
	scan := peer.sendEvent(t, &linkv1.Event{Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
		Harnesses: []*linkv1.Harness{{Name: revisionThreeHarness, Version: &version}},
	}}})
	peer.awaitAck(t, scan)
	describe := peer.awaitCommand(t, "the description command", func(command *linkv1.Command) bool {
		return command.GetDescribeHarness().GetHarness() == revisionThreeHarness
	})
	choice := func() []byte {
		return storetest.Scalar[[]byte](t, f.observer, `SELECT result FROM harness_choices
			WHERE machine_id=$1 AND harness=$2 AND describe_command_id=$3`, f.machine.ID, revisionThreeHarness, describe.GetId())
	}
	if choice() != nil {
		t.Fatal("The scan stored a description before any report.")
	}

	frame := func(number uint64, report []byte) []byte {
		event := protowire.AppendVarint(protowire.AppendTag(nil, revisionThreeEventField("number"), protowire.VarintType), number)
		event = append(event, revisionThreeField(revisionThreeEventField("harness_described"), report)...)
		if len(event) >= revisionThreeInnerBudget {
			t.Fatal("The description event crossed the inner limit.")
		}
		return revisionThreeField(revisionThreeOpenField("event"), event)
	}
	// The oversized description arrives as two occurrences of 3 and 32,766 bytes. They merge to 32,766 bytes.
	first := revisionThreeMarshal(t, &linkv1.HarnessDescription{AdapterVersion: "x"})
	second := revisionThreeDescriptionBytes(t, "fixture-over", revisionThreeDescriptionBudget+1-len(first))
	over := revisionThreeDescribed(t, describe.GetId(), first, second)
	var merged linkv1.HarnessDescribed
	if len(first)+len(second) != revisionThreeDescriptionBudget+1 || proto.Unmarshal(over, &merged) != nil ||
		proto.Size(merged.GetDescription()) >= revisionThreeDescriptionBudget || !merged.GetDescription().GetCut() {
		t.Fatal("The merged description fixture did not decode below its received size.")
	}
	exact := revisionThreeDescribed(t, describe.GetId(),
		revisionThreeDescriptionBytes(t, revisionThreeAdapter, revisionThreeDescriptionBudget))
	next := peer.written + 1
	wire[next], wire[next+1] = frame(next, over), frame(next+1, exact)

	peer.event(t, revisionThreeFacts("unused", nil))
	if revisionThreeMark(t, f.observer, f.machine.ID) != next || choice() != nil {
		t.Fatal("The description above its received limit changed the choice or lost its event number.")
	}
	peer.event(t, revisionThreeFacts("unused", nil))
	saved := new(webv1.HarnessChoice)
	if raw := choice(); raw == nil || proto.Unmarshal(raw, saved) != nil ||
		saved.GetDescription().GetAdapterVersion() != revisionThreeAdapter || !saved.GetDescription().GetCut() {
		t.Fatal("The correlated description at its received limit did not change the choice.")
	}
	peer.result(t, describe, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.written)
}

// revisionThreeLeads is the number of leads in the backlog. This fixture sets the machine limit to 64.
const revisionThreeLeads = 64

type revisionThreeLead struct {
	repository, project, agent, start string
}

func TestServerLinkRevisionThreeFeedBudget(t *testing.T) {
	t.Parallel()
	server := servertest.Start(t, servertest.Options{Password: revisionThreePassword})
	machine, clients := joinFixtureWiringMachine(t, server)
	approveFixtureWiringMachine(t, clients, machine.ID)
	observer := fixtureLinkObserver(t, server)
	web := revisionThreeWebClient(t, server)
	projects := lgtmv1connect.NewProjectServiceClient(web, server.URL)
	agents := lgtmv1connect.NewAgentServiceClient(web, server.URL)
	root := revisionThreeRoot
	peer := connectRevisionThree(t, revisionThreeLeadLink(server), machine, 0)
	peer.qualifyLead(t, "Feed budget", &root)

	leads := make([]revisionThreeLead, revisionThreeLeads)
	for i := range leads {
		peer.heartbeat(t)
		name := fmt.Sprintf("backlog-%02d", i)
		creation := beginRepositoryCreation(t, projects, machine.ID, name, "fixture-backlog-repository-"+name)
		command := awaitCreationCommand(t, peer, creation, name, "a backlog creation command")
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_RepositoryMade{RepositoryMade: &linkv1.RepositoryMade{
			OperationId: command.GetMakeRepository().GetOperationId(), CommandId: command.GetId(),
			Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
				ResolvedPath: root + "/" + name, Name: name, MainBranch: "main", CheckedOutBranch: proto.String("main"), Clean: true,
			}},
		}}})
		peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.written)
		created := creation.Wait(t)
		if created.err != nil || created.reply.Msg.GetRepository().GetId() == "" {
			t.Fatal("A backlog repository was not created.")
		}
		leads[i].repository = created.reply.Msg.GetRepository().GetId()
	}
	// Each lead is the repository agent of its own repository. A repository project's lead reserves
	// its folder, and this check is about when the inventory releases those folders.
	for i := range leads {
		peer.heartbeat(t)
		reply, err := projects.CreateProject(t.Context(), keyedRequest(&webv1.CreateProjectRequest{
			RunnerId: machine.ID, RepositoryId: leads[i].repository, Goal: revisionThreeGoal, Harness: revisionThreeLeadHarness,
			Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
		}, fmt.Sprintf("fixture-backlog-project-%02d", i)))
		if err != nil {
			t.Fatalf("A backlog project was not created: %v", err)
		}
		leads[i].project, leads[i].agent = reply.Msg.GetProjectId(), reply.Msg.GetLeadAgentId()
		start := peer.awaitCommand(t, "a backlog start", func(command *linkv1.Command) bool {
			return command.GetStartAgent().GetAgentId() == leads[i].agent
		})
		leads[i].start = start.GetId()
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: leads[i].agent, StartId: leads[i].start, RunId: machine.RunID, SessionId: fmt.Sprintf("backlog-session-%02d", i),
			ObservedSelection: leadObservation(t, start),
		}}})
		peer.result(t, start, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.written)
	}
	storetest.Poll(t, "every backlog start settling", func() bool {
		return storetest.Scalar[bool](t, observer, `SELECT count(*)=$2 FROM link_commands
			WHERE machine_id=$1 AND action='start_agent' AND outcome='done'`, machine.ID, revisionThreeLeads)
	})
	if !storetest.Scalar[bool](t, observer, `SELECT count(*)=$2 FROM agents
		WHERE machine_id=$1 AND state IN ('starting', 'working', 'idle') AND holds_folder`, machine.ID, revisionThreeLeads) {
		t.Fatal("The backlog leads did not run with their folders held.")
	}

	// The owner stops every lead while the machine is offline. The stops reach the next stream.
	peer.close()
	for i := range leads {
		if _, err := agents.StopAgent(t.Context(), keyedRequest(&webv1.StopAgentRequest{AgentId: leads[i].agent},
			fmt.Sprintf("fixture-backlog-stop-%02d", i))); err != nil {
			t.Fatalf("The offline stop was refused with code %s.", connect.CodeOf(err))
		}
	}
	mark := revisionThreeMark(t, observer, machine.ID)
	machine.AcknowledgedEventNumber, machine.LastEventNumber = mark, mark
	peer = connectRevisionThree(t, revisionThreeLeadLink(server), machine, mark)
	inventoryNumber := mark + 1
	stops := make([]string, 0, revisionThreeLeads)
	for range leads {
		peer.heartbeat(t)
		stop := peer.awaitCommand(t, "an owner stop", func(command *linkv1.Command) bool {
			return slices.ContainsFunc(leads, func(lead revisionThreeLead) bool {
				return command.GetStopAgent().GetStartId() == lead.start && command.GetStopAgent().GetAgentId() == lead.agent
			})
		})
		stops = append(stops, stop.GetId())
		// The runner confirms each stop before it writes the inventory that covers the results.
		peer.result(t, stop, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, inventoryNumber)
	}
	storetest.Poll(t, "every stop result staging for the inventory", func() bool {
		return storetest.Scalar[bool](t, observer, `SELECT count(*)=$2 FROM link_commands
			WHERE id = ANY($1) AND staged_event_number=$3 AND outcome IS NULL`, stops, len(stops), int64(inventoryNumber))
	})

	revisions := make(map[string]int64, len(leads))
	for _, lead := range leads {
		revisions[lead.agent] = storetest.Scalar[int64](t, observer, "SELECT thread_revision FROM agents WHERE id=$1", lead.agent)
	}
	watchCtx, cancelWatches := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancelWatches()
	leadWatch, err := agents.WatchAgents(watchCtx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil || !leadWatch.Receive() || len(leadWatch.Msg().GetAll().GetAgents()) != revisionThreeLeads {
		t.Fatal("The lead watch did not open on its snapshot of the backlog.")
	}
	defer leadWatch.Close()
	threadWatch, err := agents.WatchThread(watchCtx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: leads[0].agent}))
	if err != nil || !threadWatch.Receive() || threadWatch.Msg().GetAll() == nil {
		t.Fatal("The thread watch did not open on its snapshot.")
	}
	defer threadWatch.Close()

	unknown := &linkv1.HeldAgentStart{AgentId: revisionThreeID(t), StartId: revisionThreeID(t), RunId: machine.RunID, ProcessAlive: true}
	head := revisionThreeFeedHead(t, observer)
	if peer.event(t, revisionThreeInventory(unknown)) != inventoryNumber {
		t.Fatal("The inventory did not take the number that the stop results cover.")
	}

	if revisionThreeMark(t, observer, machine.ID) != inventoryNumber || !revisionThreeReady(t, observer, machine.ID) {
		t.Error("The inventory did not commit one mark advance with readiness.")
	}
	inventoryTx := storetest.Scalar[string](t, observer, `SELECT xmin::text FROM link_machines
		WHERE machine_id=$1 AND event_mark=$2`, machine.ID, int64(inventoryNumber))
	if !storetest.Scalar[bool](t, observer, `SELECT count(*)=$2 FROM link_commands
		WHERE id = ANY($1) AND outcome='done' AND finished_at IS NOT NULL AND staged_event_number IS NULL`, stops, len(stops)) {
		t.Error("The inventory write did not settle every covered stop result with its outcome.")
	}
	// A lead missing from the inventory fails with process_not_reported. A
	// done stop result retires only its command, so the folder and the owner's
	// stop intent stay until a matching AgentEnded confirms the exit.
	for _, lead := range leads {
		var failed, holds bool
		var revision int64
		err := observer.QueryRow(t.Context(), `SELECT state='failed' AND failure_reason='process_not_reported', holds_folder, thread_revision
			FROM agents WHERE id=$1`, lead.agent).Scan(&failed, &holds, &revision)
		if err != nil || !failed || !holds || revision <= revisions[lead.agent] {
			t.Fatal("A lead missing from the inventory did not fail with its folder held and a new thread revision.")
		}
	}
	if !storetest.Scalar[bool](t, observer, `SELECT count(*)=$2 FROM repository_folders
		WHERE machine_id=$1 AND held_by_agent_id IS NOT NULL`, machine.ID, revisionThreeLeads) {
		t.Error("The inventory write released a folder before the runner confirmed its lead's exit.")
	}
	var cleanupID string
	if observer.QueryRow(t.Context(), `SELECT command_id FROM agent_stop_intents
		WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3 AND unknown_start`,
		machine.ID, unknown.GetAgentId(), unknown.GetStartId()).Scan(&cleanupID) != nil || cleanupID == "" ||
		revisionThreeStoredCommand(t, observer, cleanupID).GetStopAgent().GetStartId() != unknown.GetStartId() {
		t.Error("The inventory write did not store cleanup for the unknown hold.")
	}
	if !storetest.Scalar[bool](t, observer, `SELECT count(*)=$2 FROM agent_stop_intents
		WHERE machine_id=$1 AND NOT unknown_start AND owner_requested_by IS NOT NULL`, machine.ID, revisionThreeLeads) {
		t.Error("The inventory write dropped an owner stop intent before the runner confirmed its lead's exit.")
	}

	// The notification follower observes the inventory commit and publishes its own feed rows.
	if refs := storetest.Scalar[int64](t, observer, "SELECT count(*) FROM feed WHERE position>$1 AND xmin::text=$2", head, inventoryTx); refs > 7 {
		t.Errorf("The inventory write published %d feed references. Want at most seven.", refs)
	}
	for _, topic := range []string{"agents", "agent_thread"} {
		if !storetest.Scalar[bool](t, observer, `SELECT count(*)=1 AND COALESCE(bool_and(scope='' AND key='!refresh' AND change='saved'), false)
			FROM feed WHERE position>$1 AND topic=$2`, head, topic) {
			t.Errorf("The %s topic did not publish exactly one global refresh.", topic)
		}
	}
	if storetest.Scalar[bool](t, observer, `SELECT EXISTS (SELECT FROM feed WHERE position>$1
		AND topic IN ('projects', 'repositories') AND NOT (scope='' AND key='refresh' AND change='saved'))`, head) {
		t.Error("Projects published an itemized reference inside the bounded write.")
	}

	for _, watch := range []struct {
		name    string
		receive func() bool
		err     func() error
	}{
		{"lead", leadWatch.Receive, leadWatch.Err},
		{"thread", threadWatch.Receive, threadWatch.Err},
	} {
		for watch.receive() {
		}
		if code := connect.CodeOf(watch.err()); code != connect.CodeAborted {
			t.Errorf("The %s watch ended with %s after the refresh. Want aborted.", watch.name, code)
		}
	}
	reopened, err := agents.WatchAgents(watchCtx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil || !reopened.Receive() {
		t.Fatal("The lead watch did not reopen.")
	}
	defer reopened.Close()
	for _, agent := range reopened.Msg().GetAll().GetAgents() {
		if agent.GetState() != webv1.AgentState_AGENT_STATE_FAILED || !agent.GetHoldsFolder() ||
			int64(agent.GetThreadRevision()) != storetest.Scalar[int64](t, observer,
				"SELECT thread_revision FROM agents WHERE id=$1", agent.GetId()) {
			t.Fatal("The reopened lead snapshot did not show the committed final records.")
		}
	}
	thread, err := agents.WatchThread(watchCtx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: leads[0].agent}))
	if err != nil || !thread.Receive() {
		t.Fatal("The thread watch did not reopen.")
	}
	defer thread.Close()
	if got := int64(thread.Msg().GetAll().GetThreadRevision()); got != storetest.Scalar[int64](t, observer,
		"SELECT thread_revision FROM agents WHERE id=$1", leads[0].agent) {
		t.Errorf("The reopened thread snapshot has revision %d, not the committed revision.", got)
	}

	// The runner confirms each exit. Only then are the folders and owner stop intents released.
	for _, lead := range leads {
		peer.heartbeat(t)
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: lead.agent, StartId: lead.start, RunId: machine.RunID,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		}}})
	}
	if !storetest.Scalar[bool](t, observer, `SELECT count(*)=$2 AND bool_and(state='failed' AND failure_reason='process_not_reported' AND NOT holds_folder)
		FROM agents WHERE machine_id=$1 AND id = ANY($3)`, machine.ID, revisionThreeLeads, revisionThreeAgents(leads)) {
		t.Error("A matching AgentEnded did not release its failed lead's folder, or replaced its failure.")
	}
	if !storetest.Scalar[bool](t, observer, `SELECT NOT EXISTS (SELECT FROM repository_folders
		WHERE machine_id=$1 AND held_by_agent_id IS NOT NULL)`, machine.ID) {
		t.Error("A folder stayed held after the runner confirmed its lead's exit.")
	}
	if !storetest.Scalar[bool](t, observer, `SELECT NOT EXISTS (SELECT FROM agent_stop_intents
		WHERE machine_id=$1 AND NOT unknown_start)`, machine.ID) {
		t.Error("An owner stop intent stayed after the runner confirmed its lead's exit.")
	}
}

func revisionThreeAgents(leads []revisionThreeLead) []string {
	agents := make([]string, len(leads))
	for i, lead := range leads {
		agents[i] = lead.agent
	}
	return agents
}
