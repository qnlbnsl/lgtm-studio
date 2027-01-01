package machinecalls

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Stream is the server's end of one service stream. Send is called by one goroutine at a time.
type Stream interface {
	Receive() (*linkv1.ServeRequest, error)
	Send(*linkv1.ServeResponse) error
}

// PromotionReplyLimit includes time for the runner to return its receipt.
const PromotionReplyLimit = 2*time.Minute + 10*time.Second

// captureReplyLimit is longer than the 40 seconds that the runner gives a browser to capture or
// compare an interface, so the runner's own answer arrives, also from a busy machine.
const captureReplyLimit = 50 * time.Second

// Request is one call to a machine.
type Request struct {
	// Call is the call. An empty call_id gets a new identifier; a changing call names the
	// identifier of its receipt, so the machine answers a repeat from its own record.
	Call *linkv1.MachineCall
	// Upload is sent after the call as CallBytes and a CallEnd, and the machine replies after the
	// last byte. Nil sends no bytes.
	Upload []byte
	// Download is the most bytes that the reply's call sends after its reply. Zero means that the
	// reply alone ends the call.
	Download int
	// Stream receives a successful reply before its bytes arrive. When set, each
	// checked chunk goes to its writer instead of accumulating in Result.Data.
	Stream func(*linkv1.CallReply) io.Writer
}

// SetupRequest makes the call that commits a setup. Paths and metadata that are too long for one
// message follow the call as bytes.
func SetupRequest(setup *linkv1.CommitSetup) (Request, error) {
	assets := &linkv1.CommitSetup{Screens: setup.Screens, AssetPaths: setup.AssetPaths, AssetIndex: setup.AssetIndex}
	var upload []byte
	if proto.Size(assets) > importlimits.InlineBytes {
		var err error
		if upload, err = proto.Marshal(assets); err != nil {
			return Request{}, err
		}
		setup = proto.CloneOf(setup)
		setup.Screens, setup.AssetPaths, setup.AssetIndex, setup.AssetsSize = nil, nil, nil, uint64(len(upload))
	}
	return Request{Call: &linkv1.MachineCall{Changes: true, Kind: &linkv1.MachineCall_CommitSetup{CommitSetup: setup}}, Upload: upload}, nil
}

// Result is the machine's answer. A reply with the error arm is returned as a result, so that the
// caller maps its kind.
type Result struct {
	Reply *linkv1.CallReply
	// Data holds the bytes that followed the reply, in order.
	Data []byte
	// EndError is the error of a CallEnd that ended the bytes early. Nil for a clean end.
	EndError *linkv1.CallError
	// ExitCode is the exit code that the CallEnd carried. Nil without one.
	ExitCode *int32
}

// Hub holds the service stream of each machine and the calls open on it.
type Hub struct {
	dispatch func(context.Context, string, string, *linkv1.MachineCall, func() error) error
	limits   Limits

	mu    sync.Mutex
	conns map[string]*conn
	// waiters close when the machine's next service stream is ready. Stage 2, part 9, sprint C.
	waiters map[string][]chan struct{}
}

// NewHub creates the hub of one server.
func NewHub(limits Limits) *Hub {
	return &Hub{limits: limits.withDefaults(), conns: make(map[string]*conn), waiters: make(map[string][]chan struct{})}
}

// conn is one service stream of a machine.
type conn struct {
	machineID     string
	ctx           context.Context
	cancel        context.CancelCauseFunc
	stream        Stream
	linkStreamID  string
	gitRemote     bool
	designSession bool
	designRoom    bool
	// ready closes after ServeReady went out. No call is sent on the stream before it.
	ready chan struct{}

	sendMu sync.Mutex

	mu    sync.Mutex
	calls map[string]*openCall
}

// openCall is a call that waits for the machine's frames.
type openCall struct {
	socket bool
	// inbox holds the machine's frames of the call. A machine that keeps to its credit never fills it.
	inbox chan *linkv1.ServeRequest
	// broken closes when the machine sent a frame that breaks the rules of the stream.
	broken     chan struct{}
	breakFrame sync.Once
}

// inboxFrames bounds the frames of one call that wait: a reply, the chunks of the credit window,
// an end, and the credits of an upload.
const inboxFrames = 2*creditWindow + 4

// Online reports whether the machine has a service stream.
func (h *Hub) Online(machineID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.conns[machineID]
	return c != nil && c.ctx.Err() == nil && c.isReady()
}

// SupportsGitRemote reports the current service stream's capability. A link stream identifier
// additionally binds an outbox dispatch to the same authenticated connection.
func (h *Hub) SupportsGitRemote(machineID, linkStreamID string) bool {
	c := h.current(machineID)
	return c != nil && c.gitRemote && (linkStreamID == "" || linkStreamID == c.linkStreamID)
}

// SupportsDesignSession reports whether the current runner can prepare edits locally.
func (h *Hub) SupportsDesignSession(machineID string) bool {
	c := h.current(machineID)
	return c != nil && c.designSession
}

func (c *conn) isReady() bool {
	select {
	case <-c.ready:
		return true
	default:
		return false
	}
}

// WaitOnline waits until the machine has a service stream that is ready for calls. It returns at
// once when the machine has one. Stage 2, part 9, sprint C: a terminal attaches again on each new
// service stream.
func (h *Hub) WaitOnline(ctx context.Context, machineID string) error {
	h.mu.Lock()
	if c := h.conns[machineID]; c != nil && c.ctx.Err() == nil && c.isReady() {
		h.mu.Unlock()
		return nil
	}
	wake := make(chan struct{})
	h.waiters[machineID] = append(h.waiters[machineID], wake)
	h.mu.Unlock()
	select {
	case <-wake:
		return nil
	case <-ctx.Done():
		h.mu.Lock()
		list := h.waiters[machineID]
		for i, w := range list {
			if w == wake {
				h.waiters[machineID] = append(list[:i:i], list[i+1:]...)
				break
			}
		}
		if len(h.waiters[machineID]) == 0 {
			delete(h.waiters, machineID)
		}
		h.mu.Unlock()
		return context.Cause(ctx)
	}
}

// Serve runs one service stream of a machine until it ends. The first frame must be ServeOpen. A
// newer stream of the same machine ends this one with `aborted`.
func (h *Hub) Serve(ctx context.Context, machineID string, stream Stream) error {
	return h.ServeForLink(ctx, machineID, "", stream, nil)
}

// ServeForLink associates the service stream with the authenticated command stream.
func (h *Hub) ServeForLink(ctx context.Context, machineID, linkStreamID string, stream Stream, onGitRemoteReady func(string)) error {
	type received struct {
		msg *linkv1.ServeRequest
		err error
	}
	opened := make(chan received, 1)
	// A receive ends when the transport ends the stream, which happens after Serve returns.
	go func() {
		msg, err := stream.Receive()
		opened <- received{msg, err}
	}()
	var first *linkv1.ServeRequest
	select {
	case got := <-opened:
		if got.err != nil {
			return got.err
		}
		first = got.msg
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	if first.GetOpen() == nil {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(sentenceFirstFrame))
	}
	life, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	c := &conn{machineID: machineID, ctx: life, cancel: cancel, stream: stream, calls: make(map[string]*openCall), ready: make(chan struct{}),
		linkStreamID: linkStreamID, gitRemote: first.GetOpen().GetGitRemote(), designSession: first.GetOpen().GetDesignSession(),
		designRoom: first.GetOpen().GetDesignRoom()}

	h.mu.Lock()
	older := h.conns[machineID]
	h.conns[machineID] = c
	h.mu.Unlock()
	if older != nil {
		older.cancel(errReplaced)
	}
	defer func() {
		h.mu.Lock()
		if h.conns[machineID] == c {
			delete(h.conns, machineID)
		}
		h.mu.Unlock()
	}()

	if err := c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}); err != nil {
		return err
	}
	// Calls wait for ServeReady, so that the machine reads it first. The waiters for a new stream
	// of the machine go now.
	h.mu.Lock()
	close(c.ready)
	wake := h.waiters[machineID]
	delete(h.waiters, machineID)
	h.mu.Unlock()
	for _, w := range wake {
		close(w)
	}
	if c.gitRemote && onGitRemoteReady != nil {
		onGitRemoteReady(machineID)
	}
	// The receive loop ends when the stream fails, which the transport causes once Serve returns.
	go c.receive()
	<-life.Done()
	// A send that began before the end may still write; the transport closes the stream once Serve
	// returns, so Serve waits for it. Later sends see the ended context and do not write.
	c.sendMu.Lock()
	c.sendMu.Unlock()
	cause := context.Cause(life)
	switch {
	case errors.Is(cause, errReplaced):
		return connect.NewError(connect.CodeAborted, errReplaced)
	case ctx.Err() != nil:
		return context.Cause(ctx)
	default:
		return cause
	}
}

// receive routes each frame of the machine to its call.
func (c *conn) receive() {
	for {
		msg, err := c.stream.Receive()
		if err != nil {
			c.cancel(err)
			return
		}
		var id string
		switch up := msg.GetUp().(type) {
		case *linkv1.ServeRequest_Reply:
			id = up.Reply.GetCallId()
		case *linkv1.ServeRequest_Bytes:
			id = up.Bytes.GetCallId()
		case *linkv1.ServeRequest_End:
			id = up.End.GetCallId()
		case *linkv1.ServeRequest_Credit:
			id = up.Credit.GetCallId()
		case *linkv1.ServeRequest_TerminalContext:
			id = up.TerminalContext.GetCallId()
		default:
			c.cancel(connect.NewError(connect.CodeInvalidArgument, errors.New(sentenceBroken)))
			return
		}
		c.mu.Lock()
		call := c.calls[id]
		c.mu.Unlock()
		if call == nil {
			// The call ended on the server, for example at its time limit. Its late frames are dropped.
			continue
		}
		select {
		case call.inbox <- msg:
		default:
			call.breakFrame.Do(func() { close(call.broken) })
		}
	}
}

// send writes one frame. A failed write ends the stream.
func (c *conn) send(msg *linkv1.ServeResponse) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.ctx.Err() != nil {
		return NotConnected()
	}
	if err := c.stream.Send(msg); err != nil {
		c.cancel(err)
		return NotConnected()
	}
	return nil
}

func (h *Hub) current(machineID string) *conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.conns[machineID]
	if c == nil || c.ctx.Err() != nil || !c.isReady() {
		return nil
	}
	return c
}

// Call sends one call to the machine and waits for its answer. A machine without a service stream,
// or a stream that ends during the call, gives `unavailable`.
func (h *Hub) Call(ctx context.Context, machineID string, req Request) (Result, error) {
	c := h.current(machineID)
	if c == nil {
		return Result{}, NotConnected()
	}
	call := req.Call
	if op := call.GetPlanImport(); op != nil && (op.RunnerId != machineID || op.ExpiresUnixMs <= time.Now().UnixMilli() || call.Changes != op.Apply || !importlimits.MatchesInventory(op, req.Upload)) {
		return Result{}, connect.NewError(connect.CodeInvalidArgument, errors.New("The import inventory does not match the requested operation."))
	}
	if call.GetGitRemote() != nil && !c.gitRemote {
		return Result{}, connect.NewError(connect.CodeUnimplemented, errors.New("The machine does not support Git remote operations."))
	}
	if (call.GetPrepareDesign() != nil || call.GetCommitDesign() != nil || call.GetDiscardDesign() != nil) && !c.designSession {
		return Result{}, connect.NewError(connect.CodeUnimplemented, errors.New("The machine does not support design sessions."))
	}
	if call.GetCallId() == "" {
		id, err := store.NewID()
		if err != nil {
			return Result{}, err
		}
		call.CallId = id
	}
	id := call.GetCallId()
	open := &openCall{inbox: make(chan *linkv1.ServeRequest, inboxFrames), broken: make(chan struct{})}
	c.mu.Lock()
	switch {
	case c.calls[id] != nil:
		c.mu.Unlock()
		return Result{}, connect.NewError(connect.CodeAborted, errors.New(sentenceInProgress))
	case len(c.calls) >= h.limits.MaxOpen:
		c.mu.Unlock()
		return Result{}, busy()
	}
	c.calls[id] = open
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
	}()

	w := waiter{h: h, c: c, ctx: ctx, call: open, id: id}
	result, err := w.run(req)
	if err != nil && ctx.Err() != nil && c.ctx.Err() == nil {
		// The page gave up. The machine stops the call.
		_ = c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: id,
			Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "The page left the call."}}}})
	}
	return result, err
}

// waiter runs one call on its stream.
type waiter struct {
	h    *Hub
	c    *conn
	ctx  context.Context
	call *openCall
	id   string
}

func (w waiter) run(req Request) (Result, error) {
	if err := w.h.sendCall(w.ctx, w.c, req.Call); err != nil {
		return Result{}, err
	}
	var result Result
	if req.Upload != nil {
		refusal, err := w.upload(req.Upload)
		if err != nil {
			return Result{}, err
		}
		if refusal != nil {
			result.Reply = refusal
			return result, nil
		}
	}

	limit := w.h.limits.Reply
	if req.Call.GetPlanImport().GetDrawing() {
		limit = max(limit, 5*time.Minute+10*time.Second)
	}
	// The runner allows two minutes for a changing call. A promotion
	// checks out the whole tree before copying edits and the session.
	if req.Call.GetStageChatPromotion() != nil {
		limit = max(limit, PromotionReplyLimit)
	}
	if req.Call.GetPrepareDesign() != nil || w.c.designRoom && req.Call.GetWriteFile().GetDesignFile() {
		// A guarded upload can wait for the same two-minute room export as Save.
		limit = max(limit, 2*time.Minute+10*time.Second)
	}
	if exchange := req.Call.GetHttpExchange(); exchange.GetCapture() != nil || exchange.GetCompareUi() {
		limit = max(limit, captureReplyLimit)
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for result.Reply == nil {
		frame, err := w.next(timer)
		if err != nil {
			return Result{}, err
		}
		switch up := frame.GetUp().(type) {
		case *linkv1.ServeRequest_Reply:
			if up.Reply.GetResult() == nil {
				return Result{}, broken()
			}
			result.Reply = up.Reply
		case *linkv1.ServeRequest_End:
			// The machine ended the call before its reply, which carries the reason.
			if up.End.GetError() == nil {
				return Result{}, broken()
			}
			result.Reply = &linkv1.CallReply{CallId: w.id, Result: &linkv1.CallReply_Error{Error: up.End.GetError()}}
			return result, nil
		case *linkv1.ServeRequest_Credit:
			// A late credit of the upload.
		default:
			return Result{}, broken()
		}
	}
	if op := req.Call.GetPlanImport(); op != nil && result.Reply.GetError() == nil {
		receipt := result.Reply.GetPlanImport()
		if op.ExpiresUnixMs <= time.Now().UnixMilli() || !proto.Equal(op, receipt.GetOperation()) || receipt.PlanSize == 0 || receipt.PlanSize > importlimits.PlanBytes {
			return Result{}, broken()
		}
		result, err := w.download(result, int(receipt.PlanSize), nil)
		if err != nil {
			return Result{}, err
		}
		if result.EndError != nil || !importlimits.MatchesPlan(op, receipt, result.Data) {
			return Result{}, broken()
		}
		return result, nil
	}
	if scan := result.Reply.GetRepositoryScan(); scan.GetAssetIndexSize() > 0 {
		// The machine sends a long asset index after its reply.
		result, err := w.download(result, importlimits.IndexBytes, nil)
		if err != nil {
			return Result{}, err
		}
		if result.EndError != nil || uint64(len(result.Data)) != scan.AssetIndexSize {
			return Result{}, broken()
		}
		scan.AssetIndex, scan.AssetIndexSize, result.Data = result.Data, 0, nil
		return result, nil
	}
	if req.Download == 0 || result.Reply.GetError() != nil {
		return result, nil
	}
	var dst io.Writer
	if req.Stream != nil {
		dst = req.Stream(result.Reply)
	}
	return w.download(result, req.Download, dst)
}

// next waits for the call's next frame until the timer fires.
func (w waiter) next(timer *time.Timer) (*linkv1.ServeRequest, error) {
	select {
	case frame := <-w.call.inbox:
		return frame, nil
	case <-w.call.broken:
		return nil, broken()
	case <-timer.C:
		return nil, noAnswer()
	case <-w.c.ctx.Done():
		return nil, NotConnected()
	case <-w.ctx.Done():
		return nil, w.ctx.Err()
	}
}

// upload sends the bytes in chunks, with at most the credit window not yet credited, then the end.
// A machine that refuses the call before the end returns its refusal.
func (w waiter) upload(data []byte) (*linkv1.CallReply, error) {
	credit := creditWindow
	timer := time.NewTimer(w.h.limits.Idle)
	defer timer.Stop()
	for offset := 0; offset < len(data); {
		for credit == 0 {
			frame, err := w.next(timer)
			if err != nil {
				return nil, err
			}
			switch up := frame.GetUp().(type) {
			case *linkv1.ServeRequest_Credit:
				chunks := up.Credit.GetChunks()
				if chunks < 1 || chunks > creditWindow {
					return nil, broken()
				}
				credit += int(chunks)
				timer.Reset(w.h.limits.Idle)
			case *linkv1.ServeRequest_Reply:
				// The machine refused the call before its bytes ended.
				if up.Reply.GetError() == nil {
					return nil, broken()
				}
				return up.Reply, nil
			default:
				return nil, broken()
			}
		}
		end := min(offset+ChunkBytes, len(data))
		if err := w.c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{
			CallId: w.id, Offset: uint64(offset), Data: data[offset:end]}}}); err != nil {
			return nil, err
		}
		offset = end
		credit--
	}
	return nil, w.c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: w.id}}})
}

// download gathers the bytes after the reply until the call's end, and credits them in batches.
// A piece's offset is the offset of its first byte in what the call reads, so a read from an offset
// starts there; each later piece follows the one before it.
func (w waiter) download(result Result, limit int, dst io.Writer) (Result, error) {
	timer := time.NewTimer(w.h.limits.Idle)
	defer timer.Stop()
	uncredited, received := 0, 0
	var base uint64
	for {
		frame, err := w.next(timer)
		if err != nil {
			return Result{}, err
		}
		timer.Reset(w.h.limits.Idle)
		switch up := frame.GetUp().(type) {
		case *linkv1.ServeRequest_Bytes:
			data := up.Bytes.GetData()
			if received == 0 {
				base = up.Bytes.GetOffset()
			}
			if len(data) < 1 || len(data) > ChunkBytes || up.Bytes.GetOffset()-base != uint64(received) ||
				received+len(data) > limit {
				return Result{}, broken()
			}
			if dst == nil {
				result.Data = append(result.Data, data...)
			} else if _, err := dst.Write(data); err != nil {
				return Result{}, err
			}
			received += len(data)
			uncredited++
			if uncredited >= creditBatch {
				if err := w.c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Credit{Credit: &linkv1.CallCredit{
					CallId: w.id, Chunks: uint32(uncredited)}}}); err != nil {
					return Result{}, err
				}
				uncredited = 0
			}
		case *linkv1.ServeRequest_End:
			result.EndError = up.End.GetError()
			if up.End.ExitCode != nil {
				code := up.End.GetExitCode()
				result.ExitCode = &code
			}
			return result, nil
		default:
			return Result{}, broken()
		}
	}
}

// Long is a call that stays open after its reply, such as the open call of a terminal: the machine
// sends bytes after the reply until its CallEnd, the server sends bytes to the machine, each side
// keeps to the other's credit, and no time limit applies between messages. It ends with the
// machine's CallEnd, with the loss of its service stream, or with Close. A newer service stream
// takes a long call over only through a new call that its caller makes on it, such as
// AttachTerminal. Stage 2, part 9, sprint C.
type Long struct {
	endOnClose bool
	terminal   bool
	h          *Hub
	c          *conn
	id         string
	call       *openCall

	// pieces holds the machine's bytes and its end, in order.
	pieces chan Piece
	// finished closes when the call ended; err holds why, nil after a CallEnd.
	finished chan struct{}
	err      error
	closed   chan struct{}
	stop     sync.Once

	mu sync.Mutex
	// credit is how many more chunks the server may send to the machine.
	credit   int
	credited chan struct{}
	// uncredited counts the machine's chunks that the server took and did not credit yet.
	uncredited int

	writeMu sync.Mutex
	// written is the offset of the server's next byte on the call.
	written uint64
}

// Piece is one message of the machine on a long call: bytes, terminal context, or the end.
type Piece struct {
	// Offset and Data are a piece of the machine's bytes.
	Offset          uint64
	Data            []byte
	TerminalContext *linkv1.TerminalContextReport
	// End is true for the machine's CallEnd. ExitCode and EndError are its fields.
	End      bool
	ExitCode *int32
	EndError *linkv1.CallError
}

// ErrSocketLimit refuses only the new upgrade. Existing calls keep their slots.
var ErrSocketLimit = errors.New("The machine has reached its preview socket limit.")

func (c *conn) socketCount() int {
	count := 0
	for _, call := range c.calls {
		if call.socket {
			count++
		}
	}
	return count
}

// Open sends a call that stays open after its reply. A reply with the error arm ends the call and
// is returned with a nil Long, so that the caller maps its kind. The machine's bytes before the
// reply break the rules of the stream.
func (h *Hub) Open(ctx context.Context, machineID string, call *linkv1.MachineCall) (*Long, *linkv1.CallReply, error) {
	c := h.current(machineID)
	if c == nil {
		return nil, nil, NotConnected()
	}
	if call.GetJoinDesignRoom() != nil && !c.designRoom {
		return nil, nil, connect.NewError(connect.CodeUnimplemented, errors.New("Live drawing is unavailable."))
	}
	if call.GetCallId() == "" {
		id, err := store.NewID()
		if err != nil {
			return nil, nil, err
		}
		call.CallId = id
	}
	id := call.GetCallId()
	open := &openCall{socket: call.GetHttpExchange().GetWebsocket(), inbox: make(chan *linkv1.ServeRequest, inboxFrames), broken: make(chan struct{})}
	c.mu.Lock()
	switch {
	case c.calls[id] != nil:
		c.mu.Unlock()
		return nil, nil, connect.NewError(connect.CodeAborted, errors.New(sentenceInProgress))
	case open.socket && c.socketCount() >= min(commandrole.MaxPreviewSockets, h.limits.MaxOpen/2):
		c.mu.Unlock()
		return nil, nil, ErrSocketLimit
	case len(c.calls) >= h.limits.MaxOpen:
		c.mu.Unlock()
		return nil, nil, busy()
	}
	c.calls[id] = open
	c.mu.Unlock()
	l := &Long{
		h: h, c: c, id: id, call: open, pieces: make(chan Piece, creditWindow+1),
		finished: make(chan struct{}), closed: make(chan struct{}), credit: creditWindow, credited: make(chan struct{}, 1),
		endOnClose: open.socket || call.GetJoinDesignRoom() != nil,
		terminal:   call.GetOpenTerminal() != nil || call.GetAttachTerminal() != nil,
	}
	reply, err := l.awaitReply(ctx, call)
	if err != nil || reply.GetError() != nil {
		l.forget()
		if err != nil && (ctx.Err() != nil || l.endOnClose) && c.ctx.Err() == nil {
			_ = c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: id,
				Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "The page left the call."}}}})
		}
		return nil, reply, err
	}
	go l.route()
	return l, reply, nil
}

// awaitReply sends the call and waits for its reply within the reply limit.
func (l *Long) awaitReply(ctx context.Context, call *linkv1.MachineCall) (*linkv1.CallReply, error) {
	if err := l.h.sendCall(ctx, l.c, call); err != nil {
		return nil, err
	}
	w := waiter{h: l.h, c: l.c, ctx: ctx, call: l.call, id: l.id}
	timer := time.NewTimer(l.h.limits.Reply)
	defer timer.Stop()
	for {
		frame, err := w.next(timer)
		if err != nil {
			return nil, err
		}
		switch up := frame.GetUp().(type) {
		case *linkv1.ServeRequest_Reply:
			if up.Reply.GetResult() == nil {
				return nil, broken()
			}
			return up.Reply, nil
		case *linkv1.ServeRequest_End:
			if up.End.GetError() == nil {
				return nil, broken()
			}
			return &linkv1.CallReply{CallId: l.id, Result: &linkv1.CallReply_Error{Error: up.End.GetError()}}, nil
		case *linkv1.ServeRequest_Credit:
			// Credit before any byte of the server is kept for later.
			l.addCredit(up.Credit.GetChunks())
		default:
			return nil, broken()
		}
	}
}

// route sorts the machine's frames of the call until it ends: bytes and the end go to Next, and
// credit lets Write send more.
func (l *Long) route() {
	defer l.forget()
	for {
		select {
		case frame := <-l.call.inbox:
			switch up := frame.GetUp().(type) {
			case *linkv1.ServeRequest_Bytes:
				data := up.Bytes.GetData()
				if len(data) < 1 || len(data) > ChunkBytes {
					l.finish(broken())
					return
				}
				if !l.deliver(Piece{Offset: up.Bytes.GetOffset(), Data: data}) {
					return
				}
			case *linkv1.ServeRequest_TerminalContext:
				if !l.terminal {
					l.finish(broken())
					return
				}
				if !l.deliver(Piece{TerminalContext: up.TerminalContext}) {
					return
				}
			case *linkv1.ServeRequest_Credit:
				if !l.addCredit(up.Credit.GetChunks()) {
					l.finish(broken())
					return
				}
			case *linkv1.ServeRequest_End:
				piece := Piece{End: true, EndError: up.End.GetError()}
				if up.End.ExitCode != nil {
					code := up.End.GetExitCode()
					piece.ExitCode = &code
				}
				if l.deliver(piece) {
					l.finish(nil)
				}
				return
			default:
				l.finish(broken())
				return
			}
		case <-l.call.broken:
			l.finish(broken())
			return
		case <-l.c.ctx.Done():
			l.finish(NotConnected())
			return
		case <-l.closed:
			l.finish(errLongClosed)
			return
		}
	}
}

// errLongClosed is why a long call that its caller closed ended.
var errLongClosed = errors.New("The call was closed.")

// deliver hands a piece to Next. A machine that keeps to its credit never fills the queue.
func (l *Long) deliver(piece Piece) bool {
	select {
	case l.pieces <- piece:
		return true
	default:
		l.finish(broken())
		return false
	}
}

func (l *Long) addCredit(chunks uint32) bool {
	if chunks < 1 || chunks > creditWindow {
		return false
	}
	l.mu.Lock()
	l.credit = min(l.credit+int(chunks), creditWindow)
	l.mu.Unlock()
	select {
	case l.credited <- struct{}{}:
	default:
	}
	return true
}

func (l *Long) finish(err error) {
	l.mu.Lock()
	select {
	case <-l.finished:
	default:
		l.err = err
		close(l.finished)
	}
	l.mu.Unlock()
}

// forget removes the call from its stream. Later frames of it are dropped.
func (l *Long) forget() {
	l.c.mu.Lock()
	if l.c.calls[l.id] == l.call {
		delete(l.c.calls, l.id)
	}
	l.c.mu.Unlock()
}

// ID is the identifier of the call.
func (l *Long) ID() string { return l.id }

// Next returns the machine's next piece. The pieces that came before the end of the call come
// first. After the call ended, Next returns why: nil after the machine's CallEnd was returned as
// a piece, `unavailable` after the stream was lost.
func (l *Long) Next(ctx context.Context) (Piece, error) {
	select {
	case piece := <-l.pieces:
		return piece, l.took(piece)
	default:
	}
	select {
	case piece := <-l.pieces:
		return piece, l.took(piece)
	case <-l.finished:
		select {
		case piece := <-l.pieces:
			return piece, l.took(piece)
		default:
		}
		if l.err == nil {
			return Piece{}, io.EOF
		}
		return Piece{}, l.err
	case <-ctx.Done():
		return Piece{}, context.Cause(ctx)
	}
}

// took credits the machine's chunks in batches as the caller takes them.
func (l *Long) took(piece Piece) error {
	if piece.End {
		return nil
	}
	l.mu.Lock()
	l.uncredited++
	chunks := 0
	if l.uncredited >= creditBatch {
		chunks, l.uncredited = l.uncredited, 0
	}
	l.mu.Unlock()
	if chunks == 0 {
		return nil
	}
	return l.c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Credit{Credit: &linkv1.CallCredit{CallId: l.id, Chunks: uint32(chunks)}}})
}

// Write sends bytes to the machine on the call, in chunks that keep to the machine's credit. It
// waits for credit until ctx ends or the call ends.
func (l *Long) Write(ctx context.Context, data []byte) error {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	for len(data) > 0 {
		for {
			l.mu.Lock()
			if l.credit > 0 {
				l.credit--
				l.mu.Unlock()
				break
			}
			l.mu.Unlock()
			select {
			case <-l.credited:
			case <-l.finished:
				return l.endError()
			case <-ctx.Done():
				return context.Cause(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-l.finished:
			return l.endError()
		default:
		}
		size := min(len(data), ChunkBytes)
		if err := l.c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{
			CallId: l.id, Offset: l.written, Data: data[:size]}}}); err != nil {
			return err
		}
		l.written += uint64(size)
		data = data[size:]
	}
	return nil
}

// endError is the error of a write on a call that ended.
func (l *Long) endError() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil || errors.Is(l.err, errLongClosed) {
		return NotConnected()
	}
	return l.err
}

// Done closes when the call ended.
func (l *Long) Done() <-chan struct{} { return l.finished }

// OnDisconnect interrupts a blocked page write when the service stream goes away.
// A normal CallEnd still arrives in order, after any queued bytes.
func (l *Long) OnDisconnect(end func()) func() bool {
	return context.AfterFunc(l.c.ctx, end)
}

// Close ends the call. Preview sockets and drawing joins belong to the call. Terminals outlive it.
func (l *Long) Close() {
	l.stop.Do(func() {
		close(l.closed)
		if l.endOnClose {
			_ = l.c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: l.id}}})
		}
	})
}

// SetDispatch installs a transaction-aware last check before a machine call reaches transport.
func (h *Hub) SetDispatch(dispatch func(context.Context, string, string, *linkv1.MachineCall, func() error) error) {
	h.dispatch = dispatch
}
func (h *Hub) sendCall(ctx context.Context, c *conn, call *linkv1.MachineCall) error {
	send := func() error { return c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Call{Call: call}}) }
	if h.dispatch != nil {
		return h.dispatch(ctx, c.machineID, c.linkStreamID, call, send)
	}
	return send()
}

// KeptFile returns the end of a refusal's sentence that names the file with another program's edit, which
// a refused write left beside its target. Without such a file it is empty.
func KeptFile(failure *linkv1.CallError) string {
	name := failure.GetKeptFile()
	if name == "" || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return ""
	}
	return " Another program saved the file twice during the write. The last text is in the file " + name + " beside it."
}
