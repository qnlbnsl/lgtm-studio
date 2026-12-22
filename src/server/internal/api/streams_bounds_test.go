package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

// The bounds of the contract's StreamService.
const (
	contractSharedStreams = 64
	contractStreamWatches = 512
)

// lingeringClientsProbe holds each WatchClients call open, and after its end it lingers a moment
// before it returns, as a watch that finishes a read does.
type lingeringClientsProbe struct {
	webrpc.UnimplementedClientServiceHandler
	open atomic.Int32
}

func (p *lingeringClientsProbe) WatchClients(ctx context.Context, _ *connect.Request[webv1.WatchClientsRequest], _ *connect.ServerStream[webv1.WatchClientsResponse]) error {
	p.open.Add(1)
	defer p.open.Add(-1)
	<-ctx.Done()
	time.Sleep(300 * time.Millisecond)
	return ctx.Err()
}

// panickingProjects panics in WatchRepositories and holds WatchProjects open without a response.
type panickingProjects struct {
	webrpc.UnimplementedProjectServiceHandler
}

func (panickingProjects) WatchRepositories(context.Context, *connect.Request[webv1.WatchRepositoriesRequest], *connect.ServerStream[webv1.WatchRepositoriesResponse]) error {
	panic("the probe's watch broke")
}

func (panickingProjects) WatchProjects(ctx context.Context, _ *connect.Request[webv1.WatchProjectsRequest], _ *connect.ServerStream[webv1.WatchProjectsResponse]) error {
	<-ctx.Done()
	return ctx.Err()
}

// streamBench is one server with StreamService and a session that opens shared streams on it.
type streamBench struct {
	t       *testing.T
	ctx     context.Context
	fixture sessionDatabase
	token   string
	streams webrpc.StreamServiceClient
}

func newStreamBench(t *testing.T, options api.Options, wrap func(http.Handler) http.Handler) *streamBench {
	t.Helper()
	fixture := newSessionDatabase(t)
	token, err := fixture.sessions.Issue(t.Context())
	if err != nil {
		t.Fatalf("Issuing the probe session failed: %v", err)
	}
	options.Sessions = fixture.sessions
	options.Origins = testOriginPolicy(t, loopbackOrigin)
	options.Session = api.NewSessionService(fixture.password, fixture.sessions)
	options.Streams = true
	var handler http.Handler = api.NewHandler(options)
	if wrap != nil {
		handler = wrap(handler)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	httpClient := &http.Client{Transport: &http.Transport{}}
	t.Cleanup(httpClient.CloseIdleConnections)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	return &streamBench{t: t, ctx: ctx, fixture: fixture, token: token, streams: webrpc.NewStreamServiceClient(httpClient, server.URL)}
}

func (b *streamBench) cookie() string {
	return (&http.Cookie{Name: auth.CookieName, Value: b.token}).String()
}

// open opens one shared stream and returns its name, or the refusal of OpenStreams.
func (b *streamBench) open() (*connect.ServerStreamForClient[webv1.OpenStreamsResponse], string, error) {
	b.t.Helper()
	req := connect.NewRequest(&webv1.OpenStreamsRequest{})
	req.Header().Set("Cookie", b.cookie())
	stream, err := b.streams.OpenStreams(b.ctx, req)
	if err != nil {
		return nil, "", err
	}
	b.t.Cleanup(func() { _ = stream.Close() })
	if !stream.Receive() {
		return nil, "", stream.Err()
	}
	return stream, stream.Msg().GetOpenedId(), nil
}

func (b *streamBench) start(streamID string, watchID uint32, procedure string, msg proto.Message) error {
	b.t.Helper()
	raw, err := proto.Marshal(msg)
	if err != nil {
		b.t.Fatal(err)
	}
	req := connect.NewRequest(&webv1.StartStreamRequest{StreamId: streamID, WatchId: watchID, Procedure: procedure, Request: raw})
	req.Header().Set("Cookie", b.cookie())
	_, err = b.streams.StartStream(b.ctx, req)
	return err
}

// ended waits for the end of a shared stream and returns its error.
func ended(t *testing.T, stream *connect.ServerStreamForClient[webv1.OpenStreamsResponse], within time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		for stream.Receive() {
		}
		done <- stream.Err()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(within):
		t.Fatalf("The shared stream did not end within %v.", within)
		return nil
	}
}

// TestSharedStreamEndsWithTheServer covers finding m1 of review s1-review-server-usage-api. The end
// of the server's lifetime ends a shared stream at once with `unavailable`, and OpenStreams returns
// only after the watches that it carries have returned, so the server's join covers them.
func TestSharedStreamEndsWithTheServer(t *testing.T) {
	t.Parallel()
	clients := &lingeringClientsProbe{}
	shutdown, stop := context.WithCancel(t.Context())
	defer stop()
	openAtReturn := atomic.Int32{}
	openAtReturn.Store(-1)
	returned := make(chan struct{})
	b := newStreamBench(t, api.Options{Clients: clients, StreamShutdown: shutdown}, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r)
			if r.URL.Path == webrpc.StreamServiceOpenStreamsProcedure {
				openAtReturn.Store(clients.open.Load())
				close(returned)
			}
		})
	})
	stream, id, err := b.open()
	if err != nil {
		t.Fatalf("OpenStreams failed: %v", err)
	}
	const watches = 3
	for watch := uint32(1); watch <= watches; watch++ {
		if err := b.start(id, watch, webrpc.ClientServiceWatchClientsProcedure, &webv1.WatchClientsRequest{}); err != nil {
			t.Fatalf("StartStream of watch %d failed: %v", watch, err)
		}
	}
	for clients.open.Load() != watches {
		select {
		case <-b.ctx.Done():
			t.Fatalf("%d watches are open, want %d.", clients.open.Load(), watches)
		case <-time.After(10 * time.Millisecond):
		}
	}

	stop()
	if err := ended(t, stream, 3*time.Second); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("The end of the server's lifetime ended the shared stream with %v, want unavailable.", err)
	}
	select {
	case <-returned:
	case <-b.ctx.Done():
		t.Fatal("OpenStreams did not return.")
	}
	if got := openAtReturn.Load(); got != 0 {
		t.Errorf("OpenStreams returned while %d of its watches were still running.", got)
	}
}

// lockedBuffer is a log output that the watch's goroutine and the test share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// TestSharedStreamSurvivesAPanickingWatch covers finding m2 of review s1-review-server-usage-api.
// A watch that panics ends with `internal`, as a direct call ends only its own connection, and the
// shared stream goes on carrying the other watches. It also covers finding m4 of review
// s1-review-today-server: the server's log records the panic and its stack, as it records the
// panic of a direct call.
func TestSharedStreamSurvivesAPanickingWatch(t *testing.T) {
	t.Parallel()
	var logged lockedBuffer
	b := newStreamBench(t, api.Options{Projects: panickingProjects{}, Logger: slog.New(slog.NewJSONHandler(&logged, nil))}, nil)
	stream, id, err := b.open()
	if err != nil {
		t.Fatalf("OpenStreams failed: %v", err)
	}
	if err := b.start(id, 1, webrpc.ProjectServiceWatchRepositoriesProcedure, &webv1.WatchRepositoriesRequest{}); err != nil {
		t.Fatalf("StartStream failed: %v", err)
	}
	if !stream.Receive() {
		t.Fatalf("The shared stream ended after a watch panicked: %v", stream.Err())
	}
	end := stream.Msg().GetEnd()
	if end == nil || end.GetWatchId() != 1 || end.GetCode() != connect.CodeInternal.String() || end.GetMessage() == "" {
		t.Fatalf("The panicking watch ended with %v, want internal with a sentence.", stream.Msg())
	}
	if err := b.start(id, 2, webrpc.ProjectServiceWatchProjectsProcedure, &webv1.WatchProjectsRequest{}); err != nil {
		t.Errorf("The shared stream refused a watch after another watch panicked: %v", err)
	}
	// The procedure attribute also names WatchRepositories, so only a frame of the stack, which
	// names the method with its receiver type, proves that the stack was logged.
	var found bool
	for line := range strings.Lines(logged.String()) {
		var record struct{ Level, Panic, Stack string }
		if json.Unmarshal([]byte(line), &record) == nil && record.Level == "ERROR" &&
			strings.Contains(record.Panic, "the probe's watch broke") &&
			strings.Contains(record.Stack, "panickingProjects.WatchRepositories") {
			found = true
		}
	}
	if !found {
		t.Errorf("The server's log after the panic is %q, want an error with the panic's value and its stack.", logged.String())
	}
}

// TestSharedStreamBounds covers findings m5 and m6 of review s1-review-server-usage-api: a session
// holds as many shared streams as the contract allows, and the next is refused; a shared stream
// holds 512 watches, and the next is refused.
func TestSharedStreamBounds(t *testing.T) {
	t.Parallel()
	b := newStreamBench(t, api.Options{Projects: panickingProjects{}}, nil)
	var first string
	for n := 1; n <= contractSharedStreams; n++ {
		_, id, err := b.open()
		if err != nil {
			t.Fatalf("Shared stream %d of one session was refused: %v", n, err)
		}
		if first == "" {
			first = id
		}
	}
	if _, _, err := b.open(); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("Shared stream %d of one session returned %v, want resource_exhausted.", contractSharedStreams+1, err)
	}

	var wg sync.WaitGroup
	failures := make(chan error, contractStreamWatches)
	next := atomic.Uint32{}
	for range 16 {
		wg.Go(func() {
			for {
				watch := next.Add(1)
				if watch > contractStreamWatches {
					return
				}
				if err := b.start(first, watch, webrpc.ProjectServiceWatchProjectsProcedure, &webv1.WatchProjectsRequest{}); err != nil {
					failures <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("A watch within the bound was refused: %v", err)
	}
	err := b.start(first, contractStreamWatches+1, webrpc.ProjectServiceWatchProjectsProcedure, &webv1.WatchProjectsRequest{})
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("Watch %d of one shared stream returned %v, want resource_exhausted.", contractStreamWatches+1, err)
	}
}

// TestSharedStreamEndsWhenItsSessionEnds covers finding m6 of review s1-review-server-usage-api. An
// idle shared stream checks its session, and ends with `unauthenticated` once the session ends.
func TestSharedStreamEndsWhenItsSessionEnds(t *testing.T) {
	t.Parallel()
	b := newStreamBench(t, api.Options{StreamSessionCheck: 50 * time.Millisecond}, nil)
	stream, _, err := b.open()
	if err != nil {
		t.Fatalf("OpenStreams failed: %v", err)
	}
	verifier, ok := auth.TokenVerifier(b.token)
	if !ok {
		t.Fatal("The probe session's token has no verifier.")
	}
	if err := b.fixture.sessions.Revoke(b.ctx, verifier); err != nil {
		t.Fatalf("Revoking the session failed: %v", err)
	}
	if err := ended(t, stream, 5*time.Second); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("The shared stream of an ended session ended with %v, want unauthenticated.", err)
	}
}
