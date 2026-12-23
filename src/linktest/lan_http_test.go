package linktest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. A page at a plain HTTP address of the network signs in, "Add a machine" there gives a token
// that names that address, and a real runner joins at it in cleartext. The shared stream reports
// the machine coming online and going offline across its restart. The address belongs to a
// non-loopback interface of the test machine. A machine with no such address skips the check.
func TestEnrollmentOverPlainHTTPOnTheNetwork(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	host := networkIPv4(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	upstream, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal("The fixture's address did not parse.")
	}
	// The forwarder passes every byte on, the Host header among them, as the stack's web server keeps it.
	address, connections := forwardTCP(t, host, func() string { return upstream.Host })

	page, jar := networkPage(t, address)
	signIn, err := lgtmv1connect.NewSessionServiceClient(page, address).SignIn(t.Context(),
		connect.NewRequest(&webv1.SignInRequest{Password: fixturePassword}))
	if err != nil || signIn.Msg.GetResult() != webv1.SignInResult_SIGN_IN_RESULT_SIGNED_IN {
		t.Fatalf("The page at %s could not sign in: %v", address, err)
	}
	pageURL, _ := url.Parse(address)
	cookies := jar.Cookies(pageURL)
	if len(cookies) != 1 || cookies[0].Name != "lgtm_session" {
		t.Fatalf("The page at %s holds the cookies %v, want one plain session cookie.", address, cookies)
	}

	clients := lgtmv1connect.NewRunnerServiceClient(page, address)
	issued, err := clients.CreateRunnerToken(t.Context(), connect.NewRequest(&webv1.CreateRunnerTokenRequest{}))
	if err != nil {
		t.Fatalf("The page at %s could not issue a token: %v", address, err)
	}
	if issued.Msg.GetAddress() != address {
		t.Fatalf("The token names %q, want the page's address %q.", issued.Msg.GetAddress(), address)
	}

	// The machine watch spans both starts of the runner, so it has its own bound. Every other call
	// of the page keeps the page's timeout.
	streams := lgtmv1connect.NewStreamServiceClient(page, address)
	watching := *page
	watching.Timeout = 0
	watchCtx, stopWatching := fixtureContext(t, 100*time.Second)
	defer stopWatching()
	shared, err := lgtmv1connect.NewStreamServiceClient(&watching, address).
		OpenStreams(watchCtx, connect.NewRequest(&webv1.OpenStreamsRequest{}))
	if err != nil {
		t.Fatalf("The page could not open its shared stream: %v.", err)
	}
	defer shared.Close()
	if !shared.Receive() || shared.Msg().GetOpenedId() == "" {
		t.Fatalf("The shared stream sent %v with %v, want its name.", shared.Msg(), shared.Err())
	}
	if _, err := streams.StartStream(t.Context(), connect.NewRequest(&webv1.StartStreamRequest{
		StreamId: shared.Msg().GetOpenedId(), WatchId: 1, Procedure: lgtmv1connect.RunnerServiceWatchRunnersProcedure,
	})); err != nil {
		t.Fatalf("The page could not start its machine watch: %v.", err)
	}
	if frame := receiveNetworkMachineFrame(t, shared); frame.GetAll() == nil {
		t.Fatalf("The machine watch first sent %v, want the snapshot.", frame)
	}

	opts := newClient(t, new(diagnostics))
	before := connections.Load()
	ctx, cancel := fixtureContext(t, 20*time.Second)
	defer cancel()
	if runnertest.Join(ctx, opts, address, issued.Msg.GetToken()) != nil {
		t.Fatalf("The real runner did not join at %s (%s).", address, opts.Stderr.(*diagnostics).joinFailureCode())
	}
	if connections.Load() == before {
		t.Fatal("The join did not pass through the address of the network.")
	}
	if saved := savedAddress(t, opts); saved != address {
		t.Fatalf("The runner saved the address %q, want %q.", saved, address)
	}
	id := readIdentity(t, opts).MachineID
	approve(t, clients, id, "Network fixture")

	for round := range 2 {
		before = connections.Load()
		run := startRunner(t, opts)
		waitForNetworkMachineState(t, shared, id, webv1.RunnerState_RUNNER_STATE_ONLINE)
		if connections.Load() == before {
			t.Fatalf("Start %d of the runner did not connect through the address of the network.", round+1)
		}
		run.stop(t)
		waitForNetworkMachineState(t, shared, id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	}
}

func receiveNetworkMachineFrame(t *testing.T, shared *connect.ServerStreamForClient[webv1.OpenStreamsResponse]) *webv1.WatchRunnersResponse {
	t.Helper()
	if !shared.Receive() {
		t.Fatalf("The shared stream ended while waiting for a machine update: %v.", shared.Err())
	}
	frame := shared.Msg().GetFrame()
	if frame == nil || frame.GetWatchId() != 1 {
		t.Fatalf("The shared stream sent %v, want a frame from the machine watch.", shared.Msg())
	}
	var update webv1.WatchRunnersResponse
	if err := proto.Unmarshal(frame.GetMessage(), &update); err != nil {
		t.Fatalf("The machine update could not be decoded: %v.", err)
	}
	return &update
}

func waitForNetworkMachineState(t *testing.T, shared *connect.ServerStreamForClient[webv1.OpenStreamsResponse], id string, state webv1.RunnerState) {
	t.Helper()
	for {
		update := receiveNetworkMachineFrame(t, shared)
		if row := update.GetSaved(); row.GetId() == id && row.GetState() == state {
			return
		}
	}
}

// networkIPv4 returns an IPv4 address of this machine outside loopback, or skips the test.
func networkIPv4(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Skipf("The interface addresses cannot be read: %v", err)
	}
	for _, address := range addresses {
		ip, ok := address.(*net.IPNet)
		if ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() && !ip.IP.IsLinkLocalUnicast() {
			return ip.IP.String()
		}
	}
	t.Skip("This machine has no IPv4 address outside loopback, so no address of a network can be checked.")
	return ""
}

// forwardTCP listens at an address of host and passes each connection to the address that upstream
// returns at that moment. It returns the plain HTTP address and the number of connections it
// accepted. Its cleanup cancels a dial in progress and joins the accept loop before it closes the
// connections and waits for their copies, so nothing starts after the cleanup.
func forwardTCP(t *testing.T, host string, upstream func() string) (string, *atomic.Int64) {
	t.Helper()
	listener, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("Cannot listen at %s: %v", host, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var accepted atomic.Int64
	var open sync.WaitGroup
	var mu sync.Mutex
	var live []net.Conn
	loop := make(chan struct{})
	go func() {
		defer close(loop)
		dialer := net.Dialer{Timeout: 5 * time.Second}
		for {
			down, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			up, err := dialer.DialContext(ctx, "tcp", upstream())
			if err != nil {
				_ = down.Close()
				continue
			}
			mu.Lock()
			live = append(live, down, up)
			mu.Unlock()
			open.Add(2)
			pass := func(to, from net.Conn) {
				defer open.Done()
				_, _ = io.Copy(to, from)
				_ = to.Close()
				_ = from.Close()
			}
			go pass(up, down)
			go pass(down, up)
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = listener.Close()
		<-loop
		mu.Lock()
		for _, conn := range live {
			_ = conn.Close()
		}
		mu.Unlock()
		open.Wait()
	})
	return "http://" + listener.Addr().String(), &accepted
}

// networkPage is the website's runner on a page at address: cleartext HTTP/2, a cookie jar, and the
// page's Origin on every call, as a browser sends it.
func networkPage(t *testing.T, address string) (*http.Client, *cookiejar.Jar) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal("The page could not create its cookie jar.")
	}
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: &protocols, Proxy: nil}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{
		Transport: roundTripper(func(request *http.Request) (*http.Response, error) {
			if !strings.HasPrefix(request.URL.String(), address+"/") {
				return nil, errors.New("the page calls only its own address")
			}
			request = request.Clone(request.Context())
			request.Header.Set("Origin", address)
			return transport.RoundTrip(request)
		}),
		Jar:     jar,
		Timeout: 30 * time.Second,
	}, jar
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

// savedAddress reads the server address that the runner keeps for its next start.
func savedAddress(t *testing.T, opts runnertest.Options) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(opts.StateDir, "identity.json"))
	var saved struct {
		Address string `json:"address"`
	}
	if err != nil || json.Unmarshal(data, &saved) != nil {
		t.Fatal("The runner's identity could not be read.")
	}
	return saved.Address
}
