package linktest

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

type restAFixture struct {
	*sprintSevenFixture
	files      lgtmv1connect.FileServiceClient
	git        lgtmv1connect.GitServiceClient
	work       *partThreeBFixture
	wire       *restARelay
	main       *webv1.CheckoutRef
	cutService context.CancelFunc
}

func newRestAFixture(t *testing.T, withAgents bool) *restAFixture {
	t.Helper()
	return newRestAWithOptions(t, withAgents, servertest.Options{})
}

func newRestAWithOptions(t *testing.T, withAgents bool, opts servertest.Options, configure ...func(*runnertest.Options)) *restAFixture {
	t.Helper()
	requirePostgres(t)
	life := &lifecycleFixture{arrivals: make(chan *relayLeg, 16), written: make(map[string]bool)}
	opts.Password = fixturePassword
	life.server = startPairedServer(t, opts)
	life.page = life.server.Clients(t)
	life.projects = projectService(life.server)
	httpClient := copyProjectHTTPClient(life.server.HTTPClient)
	life.agents = lgtmv1connect.NewAgentServiceClient(httpClient, life.server.URL)
	wire := startRestARelay(t, life.server.Link(), life.beforeReply)
	wire.serveURL = life.server.URL
	life.relay = wire.relay
	life.collectLegs(t)
	life.opts = newClient(t, new(diagnostics))
	life.id = join(t, life.page, life.opts, wire.address)
	home := life.opts.Getenv("HOME")
	life.root = filepath.Join(home, "repositories")
	if err := os.Mkdir(life.root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeItemSevenSettings(t, life.opts.StateDir, life.root, 4)

	seven := &sprintSevenFixture{sprintSixFixture: &sprintSixFixture{lifecycleFixture: life},
		startCommands: make(map[string]*linkv1.StartAgent)}
	if withAgents {
		installVersionProbe(t, &life.opts)
		life.scripts = filepath.Join(home, "scripts")
		life.markers = filepath.Join(home, "markers")
		for _, dir := range []string{life.scripts, life.markers} {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		seven.writeDescription(t, true)
		life.tools = sprintSixTools(t, life.scripts, nil)
		attachSprintFiveRunner(&life.opts, life.tools)
		life.scenario = seven.scenario
		life.log = startLifecycleAgentLog(t, life.agents)
		t.Cleanup(func() { life.cleanupGroups(t) })
	}
	if withAgents {
		life.db = openObserver(t, life.server)
	}
	for _, setup := range configure {
		setup(&life.opts)
	}
	approve(t, life.page, life.id, "Files and Git machine")
	life.run = startRunner(t, life.opts)
	life.leg = life.nextWelcomed(t, "the Files and Git machine's Welcome")
	f := &restAFixture{
		sprintSevenFixture: seven, wire: wire,
		files: lgtmv1connect.NewFileServiceClient(httpClient, life.server.URL),
		git:   lgtmv1connect.NewGitServiceClient(httpClient, life.server.URL),
		work: &partThreeBFixture{partThreeAFixture: &partThreeAFixture{sprintSevenFixture: seven,
			work: lgtmv1connect.NewWorkServiceClient(httpClient, life.server.URL)}},
	}
	f.waitService(t)
	waitForClient(t, life.page, life.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	checkout, _, _ := gitCheckout(t)
	life.checkout = filepath.Join(life.root, "checkout")
	if err := os.Rename(checkout, life.checkout); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, life.checkout, "config", "user.name", "Fixture")
	sprintSevenGit(t, life.checkout, "config", "user.email", "fixture@example.invalid")
	reply := f.addCheckout(t, life.checkout)
	life.repositoryID = reply.GetRepository().GetId()
	f.main = &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: reply.GetFolder().GetId()}}
	return f
}

func (f *restAFixture) addCheckout(t *testing.T, path string) *webv1.AddRepositoryResponse {
	t.Helper()
	return requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), path), f.id, path)
}

func (f *restAFixture) waitService(t *testing.T) {
	t.Helper()
	f.cutService = receive(t, f.wire.ready, "the service stream's ServeReady")
}

func (f *restAFixture) checkouts(t *testing.T, request *webv1.ListCheckoutsRequest) []*webv1.Checkout {
	t.Helper()
	return restARPC(t, "list checkouts", f.files.ListCheckouts, request).GetCheckouts()
}

func (f *restAFixture) lead(t *testing.T, goal string) (id, project, path string) {
	t.Helper()
	id, _, project = f.createLead(t, goal)
	path = f.idle(t, id).GetWorktreePath()
	if path == "" {
		t.Fatal("The project lead has no worktree.")
	}
	return id, project, path
}

func (f *restAFixture) setPlan(plan func(int, string, *linkv1.StartAgent) sprintSevenConfig) {
	f.planMu.Lock()
	defer f.planMu.Unlock()
	f.plan7 = plan
}

func restAAgent(agentID string) *webv1.CheckoutRef {
	return &webv1.CheckoutRef{Place: &webv1.CheckoutRef_AgentId{AgentId: agentID}}
}

func restARPC[Request, Reply any](t *testing.T, action string, call func(context.Context, *connect.Request[Request]) (*connect.Response[Reply], error), message *Request) *Reply {
	t.Helper()
	response, err := call(t.Context(), connect.NewRequest(message))
	return restAResult(t, action, response, err)
}

func restAChange[Request, Reply any](t *testing.T, action string, call func(context.Context, *connect.Request[Request]) (*connect.Response[Reply], error), message *Request) *Reply {
	t.Helper()
	response, err := call(t.Context(), s1RepoKeyed(message))
	return restAResult(t, action, response, err)
}

func restAResult[T any](t *testing.T, action string, response *connect.Response[T], err error) *T {
	t.Helper()
	if err != nil {
		t.Errorf("Could not %s: %v.", action, err)
		return new(T)
	}
	return response.Msg
}

func restARequireError(t *testing.T, err error, code connect.Code, message string) {
	t.Helper()
	var rpcErr *connect.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code() != code || (message != "" && rpcErr.Message() != message) {
		t.Errorf("Got %v, want %s with %q.", err, code, message)
	}
}

func restAWrite(t *testing.T, dir, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func restADigest(content string) []byte {
	sum := sha256.Sum256([]byte(content))
	return sum[:]
}

// The relay passes Open and unary calls through the shared fixture, and passes Serve through
// its own handler so a test can stop delivery while the server has calls in flight.
type restARelay struct {
	*relay
	// serveURL, when set, gives each upstream Serve a connection of its own, which a cut closes.
	serveURL     string
	ready        chan context.CancelFunc
	hold         atomic.Pointer[chan string]
	checkoutPath atomic.Pointer[string]
}

func startRestARelay(t *testing.T, upstream linkv1connect.LinkServiceClient, beforeReply func(context.Context, *linkv1.OpenResponse) bool) *restARelay {
	t.Helper()
	r := &restARelay{
		relay: &relay{upstream: upstream, controls: relayControls{beforeReply: beforeReply},
			joins: make(chan joinReceipt, 8), legs: make(chan *relayLeg, 16)},
		ready: make(chan context.CancelFunc, 16),
	}
	_, handler := linkv1connect.NewLinkServiceHandler(r)
	listener := httptest.NewUnstartedServer(handler)
	listener.Config.Protocols = new(http.Protocols)
	listener.Config.Protocols.SetUnencryptedHTTP2(true)
	listener.Start()
	r.address = listener.URL
	t.Cleanup(func() {
		r.mu.Lock()
		r.closing = true
		r.mu.Unlock()
		listener.Close()
		r.workers.Wait()
	})
	return r
}

func (r *restARelay) Serve(ctx context.Context, down *connect.BidiStream[linkv1.ServeRequest, linkv1.ServeResponse]) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	upstream, drop := r.serveUpstream()
	defer drop()
	// A cancelled context does not end a Receive that waits for the server, so a cut also drops the
	// connection.
	cut := func() {
		cancel()
		drop()
	}
	up := upstream.Serve(ctx)
	defer up.CloseResponse()
	up.RequestHeader().Set("Lgtm-Link-Token", down.RequestHeader().Get("Lgtm-Link-Token"))
	go func() {
		defer up.CloseRequest()
		for {
			frame, err := down.Receive()
			if err != nil {
				cancel()
				return
			}
			if err = up.Send(frame); err != nil {
				if !errors.Is(err, io.EOF) {
					cancel()
				}
				return
			}
		}
	}()
	for {
		frame, err := up.Receive()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if held := r.hold.Load(); held != nil && frame.GetCall() != nil {
			select {
			case *held <- frame.GetCall().GetCallId():
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		if path := r.checkoutPath.Load(); path != nil && frame.GetCall() != nil {
			frame.GetCall().CheckoutPath = *path
		}
		if err := down.Send(frame); err != nil {
			return err
		}
		if frame.GetReady() != nil {
			select {
			case r.ready <- cut:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// serveUpstream returns the runner of one upstream Serve and a function that closes its connection.
// A cancelled stream alone reaches the server only at the server's next write, but a dropped
// service stream is a lost connection, which the server sees at once (A8).
func (r *restARelay) serveUpstream() (linkv1connect.LinkServiceClient, func()) {
	if r.serveURL == "" {
		return r.upstream, func() {}
	}
	var (
		mu    sync.Mutex
		conns []net.Conn
	)
	dialer := new(net.Dialer)
	transport := &http.Transport{Protocols: new(http.Protocols), Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, address)
			if err == nil {
				mu.Lock()
				conns = append(conns, conn)
				mu.Unlock()
			}
			return conn, err
		}}
	transport.Protocols.SetUnencryptedHTTP2(true)
	drop := func() {
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		transport.CloseIdleConnections()
	}
	return linkv1connect.NewLinkServiceClient(&http.Client{Transport: transport}, r.serveURL), drop
}

func (r *restARelay) holdCalls(t *testing.T) <-chan string {
	t.Helper()
	calls := make(chan string, 65)
	r.hold.Store(&calls)
	t.Cleanup(func() { r.hold.Store(nil) })
	return calls
}
