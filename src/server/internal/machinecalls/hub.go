package machinecalls

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Stream is the server's end of one service stream. Send is called by one goroutine at a time.
type Stream interface {
	Receive() (*linkv1.ServeRequest, error)
	Send(*linkv1.ServeResponse) error
}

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
	limits Limits

	mu    sync.Mutex
	conns map[string]*conn
}

// NewHub creates the hub of one server.
func NewHub(limits Limits) *Hub {
	return &Hub{limits: limits.withDefaults(), conns: make(map[string]*conn)}
}

// conn is one service stream of a machine.
type conn struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	stream Stream

	sendMu sync.Mutex

	mu    sync.Mutex
	calls map[string]*openCall
}

// openCall is a call that waits for the machine's frames.
type openCall struct {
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
	return c != nil && c.ctx.Err() == nil
}

// Serve runs one service stream of a machine until it ends. The first frame must be ServeOpen. A
// newer stream of the same machine ends this one with `aborted`.
func (h *Hub) Serve(ctx context.Context, machineID string, stream Stream) error {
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
	c := &conn{ctx: life, cancel: cancel, stream: stream, calls: make(map[string]*openCall)}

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
	// The receive loop ends when the stream fails, which the transport causes once Serve returns.
	go c.receive()
	<-life.Done()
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
	if c == nil || c.ctx.Err() != nil {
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
	if err := w.c.send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Call{Call: req.Call}}); err != nil {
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

	timer := time.NewTimer(w.h.limits.Reply)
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
	if req.Download == 0 || result.Reply.GetError() != nil {
		return result, nil
	}
	return w.download(result, req.Download)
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
func (w waiter) download(result Result, limit int) (Result, error) {
	timer := time.NewTimer(w.h.limits.Idle)
	defer timer.Stop()
	uncredited := 0
	for {
		frame, err := w.next(timer)
		if err != nil {
			return Result{}, err
		}
		timer.Reset(w.h.limits.Idle)
		switch up := frame.GetUp().(type) {
		case *linkv1.ServeRequest_Bytes:
			data := up.Bytes.GetData()
			if len(data) < 1 || len(data) > ChunkBytes || up.Bytes.GetOffset() != uint64(len(result.Data)) ||
				len(result.Data)+len(data) > limit {
				return Result{}, broken()
			}
			result.Data = append(result.Data, data...)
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
