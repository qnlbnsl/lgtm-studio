package projects_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

// The socket buffers of the real-writer fixture are small, so a frame of largeFrame bytes cannot fit into them.
const (
	smallSocketBuffer = 4 << 10
	largeFrame        = 1 << 20
)

// largeWriteProbe passes every write to the real response writer and reports the first large one.
type largeWriteProbe struct {
	http.ResponseWriter
	armed    *atomic.Bool
	entered  func()
	returned chan largeWriteResult
}

type largeWriteResult struct {
	size, written int
	err           error
}

func (w largeWriteProbe) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w largeWriteProbe) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w largeWriteProbe) Write(data []byte) (int, error) {
	if len(data) < largeFrame/2 || !w.armed.CompareAndSwap(true, false) {
		return w.ResponseWriter.Write(data)
	}
	w.entered()
	n, err := w.ResponseWriter.Write(data)
	w.returned <- largeWriteResult{size: len(data), written: n, err: err}
	return n, err
}

// smallBufferListener gives the first accepted connection a small send buffer.
// A reopened watch arrives on a later connection, which keeps the usual buffers.
type smallBufferListener struct {
	net.Listener
	accepted *atomic.Bool
}

func (l smallBufferListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if tcp, ok := conn.(*net.TCPConn); ok && err == nil && l.accepted.CompareAndSwap(false, true) {
		err = tcp.SetWriteBuffer(smallSocketBuffer)
	}
	return conn, err
}

// realWriterWatch is the repository watch served through net/http's own response writer over HTTP/1.1.
// The first watch uses small socket buffers on both ends. The reopening runner keeps the usual buffers,
// because 1 MiB through 4 KiB buffers can take longer than the send limit.
type realWriterWatch struct {
	first, reopen lgtmv1connect.ProjectServiceClient
	armed         *atomic.Bool
	entered       <-chan struct{}
	returned      chan largeWriteResult
}

func serveRealWriterWatch(t *testing.T, db *store.Store, sessions *auth.Sessions, base context.Context) realWriterWatch {
	t.Helper()
	follower, err := store.StartFollower(t.Context(), db, nil)
	if err != nil {
		t.Fatal("The real-writer fixture could not start the Store follower.")
	}
	t.Cleanup(follower.Close)
	service := projects.NewService(db, sessions, machines.NewRegistry(), nil, follower, t.Context())
	_, handler := lgtmv1connect.NewProjectServiceHandler(service)
	handler = transport.WithWriteDeadline(handler)
	armed := new(atomic.Bool)
	entered, enter := storetest.Signal(t)
	returned := make(chan largeWriteResult, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(largeWriteProbe{ResponseWriter: w, armed: armed, entered: enter, returned: returned}, r)
	}))
	server.Listener = smallBufferListener{Listener: server.Listener, accepted: new(atomic.Bool)}
	server.Config.BaseContext = func(net.Listener) context.Context { return base }
	server.Start()
	t.Cleanup(server.Close)
	dialer := new(net.Dialer)
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, address)
			if tcp, ok := conn.(*net.TCPConn); ok && err == nil {
				err = tcp.SetReadBuffer(smallSocketBuffer)
			}
			return conn, err
		},
		ReadBufferSize: smallSocketBuffer,
	}}
	t.Cleanup(client.CloseIdleConnections)
	// Without compression the large frame keeps its size on the wire.
	uncompressed := connect.WithAcceptCompression("gzip", nil, nil)
	plain := &http.Client{Transport: &http.Transport{}}
	t.Cleanup(plain.CloseIdleConnections)
	return realWriterWatch{
		first:  lgtmv1connect.NewProjectServiceClient(client, server.URL, uncompressed),
		reopen: lgtmv1connect.NewProjectServiceClient(plain, server.URL),
		armed:  armed, entered: entered, returned: returned,
	}
}

// heldLoadTracer holds the watch's load of a changed repository until its context ends.
type heldLoadTracer struct {
	armed atomic.Bool
	enter func()
}

func (h *heldLoadTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	if _, guarded := api.SessionVerifier(ctx); !guarded {
		return ctx
	}
	sql := strings.ToLower(strings.Join(strings.Fields(query.SQL), " "))
	if strings.Contains(sql, "from repositories r") && h.armed.CompareAndSwap(true, false) {
		h.enter()
		<-ctx.Done()
	}
	return ctx
}

func (h *heldLoadTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// requireReopenedWith reopens the watch and requires its snapshot to hold the repository with its full remote.
func requireReopenedWith(t *testing.T, client lgtmv1connect.ProjectServiceClient, repository *webv1.Repository) {
	t.Helper()
	list := nextProjectWatch(t, openProjectWatch(t, client), "the snapshot of the reopened watch").GetAll().GetRepositories()
	if len(list) != 1 || list[0].GetId() != repository.GetId() || list[0].GetRemote() != repository.GetRemote() {
		t.Fatalf("The reopened watch listed %d repositories. It must list the one saved repository with its full remote.", len(list))
	}
}

// TestRepositoryWatchLagEndingsWithTheRealWriter covers point 1 of issue 1706 with net/http's own writer.
// A watch that falls behind between frames ends with aborted and the fixed sentence.
// A watch that falls behind while a large frame is half written ends with a closed connection.
// After either ending, a reopened watch receives the complete list.
func TestRepositoryWatchLagEndingsWithTheRealWriter(t *testing.T) {
	t.Parallel()
	t.Run("between frames", func(t *testing.T) {
		t.Parallel()
		entered, enter := storetest.Signal(t)
		tracer := &heldLoadTracer{enter: enter}
		db := newProjectWatchStore(t, tracer)
		sessions := auth.NewSessions(db, auth.Password{})
		base, _ := watchSessionContext(t, sessions)
		served := serveRealWriterWatch(t, db, sessions, base)
		stream := openProjectWatch(t, served.first)
		requireProjectWatchSnapshot(t, nextProjectWatch(t, stream, "the empty snapshot"), projectWatchHead(t, db))

		tracer.armed.Store(true)
		repository := watchSeedRepository(t, "held load", watchSeedFolder(t, "/workspace/held-load"))
		repository.Remote = proto.String("https://example.test/held-load.git")
		writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			return insertWatchRepository(ctx, tx, repository)
		})
		storetest.Receive(t, "the watch loading the saved repository", entered)
		// The held reference counts toward the limit until the watch acknowledges it.
		appendUnrelatedProjectWatchReferences(t, db, store.MaxWatchLag-1)
		requireProjectWatchAborted(t, stream, "the watch fell behind between frames")
		requireReopenedWith(t, served.reopen, repository)
	})

	t.Run("while a large frame is half written", func(t *testing.T) {
		t.Parallel()
		db := newProjectWatchStore(t, nil)
		sessions := auth.NewSessions(db, auth.Password{})
		base, _ := watchSessionContext(t, sessions)
		served := serveRealWriterWatch(t, db, sessions, base)
		stream := openProjectWatch(t, served.first)
		requireProjectWatchSnapshot(t, nextProjectWatch(t, stream, "the empty snapshot"), projectWatchHead(t, db))

		served.armed.Store(true)
		repository := watchSeedRepository(t, "large frame", watchSeedFolder(t, "/workspace/large-frame"))
		repository.Remote = proto.String("https://example.test/" + strings.Repeat("r", largeFrame))
		writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
			return insertWatchRepository(ctx, tx, repository)
		})
		// The runner reads nothing now, so the large write stays blocked in the socket.
		storetest.Receive(t, "the watch writing the large saved frame", served.entered)
		appendUnrelatedProjectWatchReferences(t, db, store.MaxWatchLag-1)
		var write largeWriteResult
		select {
		case write = <-served.returned:
		case <-time.After(storetest.ObservationTimeout):
			t.Fatalf("The large write did not end within %v after the watch fell behind.", storetest.ObservationTimeout)
		}
		if write.err == nil || write.written <= 0 || write.written >= write.size {
			t.Fatalf("The large write returned %d of %d bytes with error %v. It must stop half written.", write.written, write.size, write.err)
		}

		if stream.Receive() {
			t.Fatal("The watch delivered the cut-off frame.")
		}
		var rpcErr *connect.Error
		if errors.As(stream.Err(), &rpcErr) && rpcErr.Code() == connect.CodeAborted {
			t.Fatalf("The watch ended with aborted after a cut-off frame. A closed connection is the only possible ending there.")
		}
		if stream.Err() == nil {
			t.Fatal("The watch ended without an error after a cut-off frame.")
		}
		requireReopenedWith(t, served.reopen, repository)
	})
}
