package api

// StreamService carries several watches of one page over one shared stream (issue 1864).
//
// A browser keeps at most six HTTP/1.1 connections to one server, and a loopback address speaks
// HTTP/1.1. Each watch of a page holds one connection, so a page with six watches leaves no
// connection for the owner's calls. With this service a page holds one connection for all of its
// watches.
//
// The server runs each watch as an in-process call of the router, with the cookie and the origin
// of the call that started it. A watch on the shared stream therefore passes the same origin gate,
// session gate, limits and write deadlines as a direct call of the same procedure.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

const (
	// maxSharedStreams bounds the shared streams of one session, one for each open tab. Over
	// HTTP/1.1 the browser's own bound of six connections to one server stops tabs long before
	// this bound. Over HTTP/2 every tab shares one connection, and this bound is the only one, so
	// it leaves room for many open tabs. A shared stream costs one goroutine and its watches, and
	// each of its watches is bounded by maxStreamWatches.
	maxSharedStreams = 64
	// maxStreamWatches bounds the live watches of one shared stream. The bell alone holds one watch
	// of reviews for each project that is not archived, so the bound leaves room for many projects.
	maxStreamWatches = 512
	// streamFrameMaxBytes bounds one response of a watch that the shared stream forwards.
	streamFrameMaxBytes = 16 << 20
	// streamErrorMaxBytes bounds the error body of a watch that was refused before it streamed.
	streamErrorMaxBytes = 64 << 10
	// streamSessionInterval is how often an idle shared stream checks its session.
	streamSessionInterval = 30 * time.Second
)

const (
	messageStreamEnded    = "The shared stream has ended."
	messageServerStopping = "The server is stopping."
	messageStreamFull     = "The shared stream holds as many watches as it may."
	messageStreamsFull    = "This session holds as many shared streams as it may."
	messageNotAWatch      = "The procedure is not a watch of the website."
	messageWatchIDUsed    = "The watch number is in use on this shared stream."
	messageWatchBroken    = "The watch sent a response that the server could not read."
	connectStreamingProto = "application/connect+proto"
)

// The headers of a starting call that the in-process call of its watch carries.
var forwardedStreamHeaders = []string{"Cookie", "Origin", "Sec-Fetch-Site"}

// streamHostHeader carries the host of the starting call to the inner call of a watch. It is set
// by StartStream only and removed before the router reads the request, so a page cannot send it.
const streamHostHeader = "X-Lgtm-Stream-Host"

type streamHub struct {
	router   http.Handler
	sessions *auth.Sessions
	interval time.Duration
	log      *slog.Logger
	// shutdown ends every shared stream when it ends. A nil context never ends.
	shutdown context.Context

	mu      sync.Mutex
	streams map[string]*sharedStream
}

type sharedStream struct {
	verifier auth.Verifier
	ctx      context.Context
	out      chan *lgtmv1.OpenStreamsResponse

	mu      sync.Mutex
	watches map[uint32]*streamWatch
	// runs counts the goroutines of the stream's watches. OpenStreams waits for them, so that the
	// server's join of active handlers also covers the watches of a shared stream.
	runs sync.WaitGroup
}

type streamWatch struct {
	cancel context.CancelFunc
}

func newStreamHub(router http.Handler, sessions *auth.Sessions, shutdown context.Context, interval time.Duration, log *slog.Logger) *streamHub {
	if shutdown == nil {
		shutdown = context.Background()
	}
	if interval <= 0 {
		interval = streamSessionInterval
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &streamHub{router: router, sessions: sessions, interval: interval, log: log, shutdown: shutdown,
		streams: make(map[string]*sharedStream)}
}

// OpenStreams names a new shared stream and then forwards the responses and ends of its watches.
func (h *streamHub) OpenStreams(ctx context.Context, _ *connect.Request[lgtmv1.OpenStreamsRequest], stream *connect.ServerStream[lgtmv1.OpenStreamsResponse]) error {
	verifier, ok := SessionVerifier(ctx)
	if !ok {
		return publicError(auth.ErrNoSession)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	id, err := newStreamID()
	if err != nil {
		return connect.NewError(connect.CodeInternal, errors.New(messageInternal))
	}
	shared := &sharedStream{verifier: verifier, ctx: ctx, out: make(chan *lgtmv1.OpenStreamsResponse), watches: make(map[uint32]*streamWatch)}
	if err := h.add(id, shared); err != nil {
		return err
	}
	defer h.remove(id)
	defer func() {
		// StartStream checks the stream's context under the same lock, so after this cancel it
		// registers no watch, and every watch that it registered before is counted in runs.
		shared.mu.Lock()
		cancel()
		shared.mu.Unlock()
		shared.runs.Wait()
	}()

	send := func(msg *lgtmv1.OpenStreamsResponse) error {
		return transport.Send(ctx, func() error { return stream.Send(msg) })
	}
	if err := send(&lgtmv1.OpenStreamsResponse{Change: &lgtmv1.OpenStreamsResponse_OpenedId{OpenedId: id}}); err != nil {
		return err
	}
	ticker := time.NewTicker(h.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.shutdown.Done():
			return connect.NewError(connect.CodeUnavailable, errors.New(messageServerStopping))
		case msg := <-shared.out:
			if err := send(msg); err != nil {
				return err
			}
		case <-ticker.C:
			if h.sessions == nil {
				continue
			}
			if err := h.sessions.Check(ctx, verifier); err != nil {
				return publicError(err)
			}
		}
	}
}

// StartStream registers one watch on a shared stream of the caller's session and starts it.
func (h *streamHub) StartStream(ctx context.Context, req *connect.Request[lgtmv1.StartStreamRequest]) (*connect.Response[lgtmv1.StartStreamResponse], error) {
	verifier, ok := SessionVerifier(ctx)
	if !ok {
		return nil, publicError(auth.ErrNoSession)
	}
	msg := req.Msg
	if !streamableProcedure(msg.GetProcedure()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New(messageNotAWatch))
	}
	shared := h.find(msg.GetStreamId(), verifier)
	if shared == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New(messageStreamEnded))
	}
	watchCtx, cancel := context.WithCancel(shared.ctx)
	watch := &streamWatch{cancel: cancel}
	id := msg.GetWatchId()
	shared.mu.Lock()
	switch {
	case shared.ctx.Err() != nil:
		shared.mu.Unlock()
		cancel()
		return nil, connect.NewError(connect.CodeNotFound, errors.New(messageStreamEnded))
	case shared.watches[id] != nil:
		shared.mu.Unlock()
		cancel()
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New(messageWatchIDUsed))
	case len(shared.watches) >= maxStreamWatches:
		shared.mu.Unlock()
		cancel()
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New(messageStreamFull))
	}
	shared.watches[id] = watch
	shared.runs.Add(1)
	shared.mu.Unlock()

	header := make(http.Header)
	for _, name := range forwardedStreamHeaders {
		for _, value := range req.Header().Values(name) {
			header.Add(name, value)
		}
	}
	// A watch on a page over plain HTTP is admitted by the address that the page was served from
	// (auth.PlainSameOrigin). The inner call has no connection of its own, so it carries the host
	// of the call that started it.
	if origin, ok := PlainPageOrigin(ctx); ok {
		if _, host, found := strings.Cut(origin, "://"); found {
			header.Set(streamHostHeader, host)
		}
	}
	go h.run(watchCtx, shared, id, watch, msg.GetProcedure(), msg.GetRequest(), header)
	return connect.NewResponse(&lgtmv1.StartStreamResponse{}), nil
}

// StopStream ends one watch. A watch or a shared stream that already ended is not an error.
func (h *streamHub) StopStream(ctx context.Context, req *connect.Request[lgtmv1.StopStreamRequest]) (*connect.Response[lgtmv1.StopStreamResponse], error) {
	verifier, ok := SessionVerifier(ctx)
	if !ok {
		return nil, publicError(auth.ErrNoSession)
	}
	if shared := h.find(req.Msg.GetStreamId(), verifier); shared != nil {
		shared.mu.Lock()
		if watch := shared.watches[req.Msg.GetWatchId()]; watch != nil {
			delete(shared.watches, req.Msg.GetWatchId())
			watch.cancel()
		}
		shared.mu.Unlock()
	}
	return connect.NewResponse(&lgtmv1.StopStreamResponse{}), nil
}

func (h *streamHub) add(id string, shared *sharedStream) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	count := 0
	for _, other := range h.streams {
		if other.verifier == shared.verifier {
			count++
		}
	}
	if count >= maxSharedStreams {
		return connect.NewError(connect.CodeResourceExhausted, errors.New(messageStreamsFull))
	}
	h.streams[id] = shared
	return nil
}

func (h *streamHub) remove(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.streams, id)
}

// find returns the live shared stream of this name when it belongs to the same session.
func (h *streamHub) find(id string, verifier auth.Verifier) *sharedStream {
	h.mu.Lock()
	defer h.mu.Unlock()
	shared := h.streams[id]
	if shared == nil || shared.verifier != verifier {
		return nil
	}
	return shared
}

// run forwards one watch until it ends, and sends its end unless the website stopped it.
func (h *streamHub) run(ctx context.Context, shared *sharedStream, id uint32, watch *streamWatch, procedure string, request []byte, header http.Header) {
	defer shared.runs.Done()
	defer watch.cancel()
	code, message := h.follow(ctx, procedure, request, header, func(frame []byte) bool {
		return shared.deliver(ctx, &lgtmv1.OpenStreamsResponse{Change: &lgtmv1.OpenStreamsResponse_Frame{
			Frame: &lgtmv1.StreamFrame{WatchId: id, Message: frame},
		}})
	})
	stopped := ctx.Err() != nil
	shared.mu.Lock()
	if shared.watches[id] == watch {
		delete(shared.watches, id)
	}
	shared.mu.Unlock()
	if !stopped {
		shared.deliver(shared.ctx, &lgtmv1.OpenStreamsResponse{Change: &lgtmv1.OpenStreamsResponse_End{
			End: &lgtmv1.StreamEnd{WatchId: id, Code: code, Message: message},
		}})
	}
}

func (s *sharedStream) deliver(ctx context.Context, msg *lgtmv1.OpenStreamsResponse) bool {
	select {
	case s.out <- msg:
		return true
	case <-ctx.Done():
		return false
	}
}

// follow runs one Watch call through the router in this process and passes on each response.
// It returns the Connect code and sentence of the call's end, or two empty strings for a clean end.
func (h *streamHub) follow(ctx context.Context, procedure string, request []byte, header http.Header, frame func([]byte) bool) (string, string) {
	body := make([]byte, 5+len(request))
	binary.BigEndian.PutUint32(body[1:5], uint32(len(request)))
	copy(body[5:], request)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, procedure, bytes.NewReader(body))
	if err != nil {
		return connect.CodeInvalidArgument.String(), messageNotAWatch
	}
	req.Host = header.Get(streamHostHeader)
	header.Del(streamHostHeader)
	req.Header = header
	req.Header.Set("Content-Type", connectStreamingProto)
	req.Header.Set("Connect-Protocol-Version", "1")

	serverEnd, readEnd := net.Pipe()
	w := &pipeResponse{header: make(http.Header), conn: serverEnd}
	served := make(chan struct{})
	go func() {
		defer close(served)
		defer serverEnd.Close()
		// A direct call's panic ends only its connection, because net/http recovers it and logs
		// it with its stack. The same panic here ends only this watch: the pipe closes, and
		// readWatch ends the watch with internal and its fixed sentence. The log records it as
		// net/http does, and leaves out the abort that ends a call on purpose.
		defer func() {
			if value := recover(); value != nil && value != http.ErrAbortHandler {
				h.log.Error("A watch on a shared stream panicked.", "procedure", procedure,
					"panic", fmt.Sprint(value), "stack", string(debug.Stack()))
			}
		}()
		h.router.ServeHTTP(w, req)
	}()
	stopReading := context.AfterFunc(ctx, func() { _ = readEnd.Close() })
	defer func() {
		stopReading()
		cancel()
		_ = readEnd.Close()
		<-served
	}()
	return readWatch(ctx, bufio.NewReader(readEnd), w, frame)
}

// readWatch reads the Connect streaming responses of one call from the pipe.
func readWatch(ctx context.Context, r *bufio.Reader, w *pipeResponse, frame func([]byte) bool) (string, string) {
	if _, err := r.Peek(1); err != nil {
		if ctx.Err() != nil {
			return connect.CodeCanceled.String(), messageCanceled
		}
		if status := w.status(); status != 0 && status != http.StatusOK {
			return codeOfStatus(status).String(), ""
		}
		return connect.CodeInternal.String(), messageWatchBroken
	}
	if status := w.status(); status != http.StatusOK {
		var reply struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		raw, _ := io.ReadAll(io.LimitReader(r, streamErrorMaxBytes))
		if json.Unmarshal(raw, &reply) != nil || reply.Code == "" {
			return codeOfStatus(status).String(), ""
		}
		return reply.Code, reply.Message
	}
	var prefix [5]byte
	for {
		if _, err := io.ReadFull(r, prefix[:]); err != nil {
			if ctx.Err() != nil {
				return connect.CodeCanceled.String(), messageCanceled
			}
			return connect.CodeInternal.String(), messageWatchBroken
		}
		size := binary.BigEndian.Uint32(prefix[1:5])
		if size > streamFrameMaxBytes {
			return connect.CodeResourceExhausted.String(), messageWatchBroken
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(r, data); err != nil {
			if ctx.Err() != nil {
				return connect.CodeCanceled.String(), messageCanceled
			}
			return connect.CodeInternal.String(), messageWatchBroken
		}
		switch prefix[0] {
		case 0:
			if !frame(data) {
				return connect.CodeCanceled.String(), messageCanceled
			}
		case 2:
			var end struct {
				Error *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(data, &end) != nil {
				return connect.CodeInternal.String(), messageWatchBroken
			}
			if end.Error == nil {
				return "", ""
			}
			return end.Error.Code, end.Error.Message
		default:
			// The call sends no compressed message, because the request accepts no compression.
			return connect.CodeInternal.String(), messageWatchBroken
		}
	}
}

// codeOfStatus is the Connect code of an HTTP status, for a refusal that carries no code.
func codeOfStatus(status int) connect.Code {
	switch status {
	case http.StatusBadRequest:
		return connect.CodeInvalidArgument
	case http.StatusUnauthorized:
		return connect.CodeUnauthenticated
	case http.StatusForbidden:
		return connect.CodePermissionDenied
	case http.StatusNotFound, http.StatusNotImplemented:
		return connect.CodeUnimplemented
	case http.StatusTooManyRequests:
		return connect.CodeResourceExhausted
	case http.StatusServiceUnavailable:
		return connect.CodeUnavailable
	default:
		return connect.CodeUnknown
	}
}

// followProcedures are the website's server streams that are not named Watch. The website sends
// every server stream through the shared stream, so a sign-in terminal, a harness install and an
// owner's terminal show their output only when the shared stream carries these too.
var followProcedures = map[string]bool{
	lgtmv1connect.SignInServiceFollowSignInOutputProcedure:            true,
	lgtmv1connect.HarnessSettingsServiceFollowHarnessInstallProcedure: true,
	lgtmv1connect.TerminalServiceAttachTerminalProcedure:              true,
}

// streamableProcedure reports whether a procedure is a server stream of the website's contract:
// a Watch call or one of followProcedures.
func streamableProcedure(procedure string) bool {
	if !webProcedures[procedure] {
		return false
	}
	if followProcedures[procedure] {
		return true
	}
	_, method, ok := strings.Cut(strings.TrimPrefix(procedure, "/"), "/")
	return ok && strings.HasPrefix(method, "Watch")
}

func newStreamID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// pipeResponse is the response writer of an in-process call. A write waits until the shared
// stream reads it, and the write deadline of each Send applies to that wait.
type pipeResponse struct {
	header http.Header
	conn   net.Conn
	code   atomic.Int32
}

func (w *pipeResponse) Header() http.Header { return w.header }

func (w *pipeResponse) WriteHeader(code int) { w.code.CompareAndSwap(0, int32(code)) }

func (w *pipeResponse) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.conn.Write(p)
}

func (w *pipeResponse) Flush() {}

func (w *pipeResponse) SetWriteDeadline(t time.Time) error { return w.conn.SetWriteDeadline(t) }

func (w *pipeResponse) status() int { return int(w.code.Load()) }
