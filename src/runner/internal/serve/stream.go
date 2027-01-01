// Package serve answers the server's machine calls on the service stream, a call beside the link's
// stream that the runner opens after every Welcome. It is part 9 of stage 2, sprint A, in
// docs/specs/2026-12-02-rest-of-the-website-design.md, "The service stream and machine calls".
//
// The runner sends ServeOpen first, and the server answers ServeReady. Each MachineCall then runs
// by itself. Its reply heads its result, its bytes follow as CallBytes of at most 32,768 bytes, and
// CallEnd ends a call that carries bytes. A sender has at most 8 chunks of one call that the
// receiver has not credited. A machine has at most 64 open calls.
package serve

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
)

// Limits of the service stream.
const (
	// ChunkBytes is the most bytes of one CallBytes.
	ChunkBytes = 32768
	// creditWindow is the most chunks of one call that the receiver has not credited.
	creditWindow = 8
	// maxOpenCalls is the most calls that a machine runs at once.
	maxOpenCalls = 64
	// bytesIdle ends a call that carries bytes when no message of it came for this long.
	bytesIdle = 60 * time.Second
)

// The fixed sentences of the stream's refusals.
const (
	detailBusy        = "The machine is busy."
	detailUnsupported = "The machine does not support this call."
	detailBadCall     = "The call is not valid."
	detailIdle        = "The call carried no bytes in time."
	detailScreen      = "The machine could not screen the text."
)

// Stream is the runner's side of LinkService.Serve. connect's BidiStreamForClient has this shape.
type Stream interface {
	Roles() (agents, previews bool)
	Send(*linkv1.ServeRequest) error
	Receive() (*linkv1.ServeResponse, error)
	CloseRequest() error
	CloseResponse() error
}

// Screen masks a text that leaves the machine with the runner's outgoing filter. It fails when the
// filter cannot be read.
type Screen func(text []byte) ([]byte, error)

// Options configure a Server.
type Options struct {
	// Designs prepares edits in a local, headless editor. Nil disables the capability.
	Designs      DesignEditor
	ImportEditor *designsession.Manager
	// StageChatPromotion copies the proven edits without releasing the source.
	StageChatPromotion func(context.Context, string, string, string, *linkv1.StageChatPromotion) (*linkv1.StageChatPromotionReply, *linkv1.CallError)
	// GenerationStateDir holds private, durable governed generation receipts.
	GenerationStateDir       string
	ImportStateDir, RunnerID string
	// ReconcileGeneration proves cleanup of a generation interrupted by a runner restart.
	ReconcileGeneration func(context.Context, *linkv1.GenerateText) *linkv1.CallError
	// Locator finds the checkouts that the runner knows.
	Locator checkout.Locator
	// RemoteCredentials requests a scoped credential for GitHub checkout operations.
	RemoteCredentials func(context.Context, string, string) (*linkv1.GetPushTokenResponse, error)
	// Screen masks the text of a file, a patch or a commit. Nil sends text as it is.
	Screen Screen
	// Now is the clock of the receipts. Nil uses time.Now.
	Now func() time.Time
	// Idle ends a call that carries bytes after this long without a message of it. Zero uses 60
	// seconds. Tests shorten it.
	Idle time.Duration
	// Generate writes a text with a harness for GenerateText (stage 2, part 9). Nil, or a result
	// without a reply and without an error, answers the call unsupported.
	Generate func(context.Context, *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError)
	// Terminals holds the machine's shells for the terminal calls (stage 2, part 9, sprint C). Nil
	// answers them unsupported.
	Terminals *terminal.Manager
	// Previews passes HttpExchange to the machine's previews (stage 2, part 9, sprint G). Nil answers
	// the call unsupported.
	Previews     Previews
	BrowserPages Previews
	// ActionLogs is the folder of the logs of the action runs, for ReadActionLog (stage 2, part 9,
	// sprint F). Empty answers the call unsupported.
	ActionLogs string
	// Archive holds the archived scratch files for ListArchive and RestoreArchived (stage 2, part 9,
	// sprint J). Nil answers them unsupported.
	Archive Archive
}

// Server answers machine calls. One Server serves every service stream of the process, so that its
// receipts outlive a stream.
type Server struct {
	designs     designProposals
	opts        Options
	receipts    *receipts
	gitReceipts *receipts
	// architecture holds the scans for the Architecture page. Nothing is made before the first call.
	architecture architectureJobs
}

// ErrNotReady says that the server did not answer ServeOpen with ServeReady.
var ErrNotReady = errors.New("serve: the server did not take the service stream")

// New returns a Server.
func New(opts Options) *Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Idle <= 0 {
		opts.Idle = bytesIdle
	}
	return &Server{designs: newDesignProposals(), opts: opts, receipts: newReceipts(opts.Now), gitReceipts: newReceipts(opts.Now)}
}

// Serve runs one service stream until it ends or ctx ends. It opens the stream with ServeOpen and
// waits for ServeReady. When the stream ends, every call in flight on it ends; a changing call that
// already started runs to its end, and its receipt answers a repeat on the next stream.
func (s *Server) Serve(ctx context.Context, stream Stream) error {
	ctx, cancel := context.WithCancel(ctx)
	session := &session{server: s, stream: stream, ctx: ctx, calls: make(map[string]*call)}
	defer func() {
		cancel()
		session.wait.Wait()
		_ = stream.CloseRequest()
		_ = stream.CloseResponse()
	}()
	go func() {
		// Receive blocks until the stream ends, so the end of ctx closes the stream.
		<-ctx.Done()
		_ = stream.CloseRequest()
		_ = stream.CloseResponse()
	}()
	agents, _ := stream.Roles()
	designs := agents && s.opts.Designs != nil
	open := &linkv1.ServeOpen{
		GitRemote:     agents && s.opts.RemoteCredentials != nil,
		DesignSession: designs,
		DesignRoom:    designs,
	}
	if err := session.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: open}}); err != nil {
		return err
	}
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	if first.GetReady() == nil {
		return ErrNotReady
	}
	for {
		frame, err := stream.Receive()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		session.receive(frame)
	}
}

// session is one service stream with its calls in flight.
type session struct {
	server *Server
	stream Stream
	ctx    context.Context
	sendMu sync.Mutex
	mu     sync.Mutex
	calls  map[string]*call
	wait   sync.WaitGroup
}

// send writes one frame. connect's streams take one sender at a time.
func (s *session) send(frame *linkv1.ServeRequest) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	return s.stream.Send(frame)
}

// receive routes one frame of the server.
func (s *session) receive(frame *linkv1.ServeResponse) {
	switch down := frame.GetDown().(type) {
	case *linkv1.ServeResponse_Call:
		s.start(down.Call)
	case *linkv1.ServeResponse_Bytes:
		if c := s.lookup(down.Bytes.GetCallId()); c != nil {
			c.receiveBytes(down.Bytes)
		}
	case *linkv1.ServeResponse_Credit:
		if c := s.lookup(down.Credit.GetCallId()); c != nil {
			c.addCredit(down.Credit.GetChunks())
		}
	case *linkv1.ServeResponse_End:
		if c := s.lookup(down.End.GetCallId()); c != nil {
			c.receiveEnd(down.End)
		}
	}
}

func (s *session) lookup(id string) *call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[id]
}

// start admits a call and runs it by itself. A call whose identifier runs already is ignored, a
// 65th open call is refused as busy, and a changing call that ran before gets its first reply.
func (s *session) start(machineCall *linkv1.MachineCall) {
	id := machineCall.GetCallId()
	if !validCallID(id) {
		return
	}
	agents, previews := s.stream.Roles()
	if !commandrole.CallAllowed(machineCall, agents, previews) {
		_ = s.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
		return
	}
	s.mu.Lock()
	if _, running := s.calls[id]; running {
		s.mu.Unlock()
		return
	}
	socket := machineCall.GetHttpExchange().GetWebsocket()
	sockets := 0
	if socket {
		for _, other := range s.calls {
			if other.socket {
				sockets++
			}
		}
	}
	if len(s.calls) >= maxOpenCalls || sockets >= commandrole.MaxPreviewSockets {
		s.mu.Unlock()
		_ = s.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY, detailBusy))
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	c := &call{
		id: id, session: s, ctx: ctx, cancel: cancel, window: creditWindow,
		socket: socket, room: machineCall.GetJoinDesignRoom() != nil,
		credited: make(chan struct{}, 1), input: make(chan *linkv1.CallBytes, 2*creditWindow), inputEnd: make(chan *linkv1.CallEnd, 1),
	}
	s.calls[id] = c
	s.wait.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wait.Done()
		defer s.forget(c)
		s.server.dispatch(c, machineCall)
	}()
}

// forget removes a finished call. Later frames of its identifier are ignored.
func (s *session) forget(c *call) {
	c.cancel()
	s.mu.Lock()
	if s.calls[c.id] == c {
		delete(s.calls, c.id)
	}
	s.mu.Unlock()
}

// validCallID accepts a lowercase UUID.
func validCallID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				return false
			}
		}
	}
	return true
}

func replyError(id string, kind linkv1.CallErrorKind, detail string) *linkv1.ServeRequest {
	return reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind, Detail: detail}}})
}

func reply(message *linkv1.CallReply) *linkv1.ServeRequest {
	return &linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: message}}
}

// call is one call in flight on a service stream.
type call struct {
	id      string
	session *session
	ctx     context.Context
	cancel  context.CancelFunc

	mu sync.Mutex
	// window is how many more chunks the runner may send before the server credits them.
	window   int
	credited chan struct{}
	// input holds the server's bytes of a call that takes bytes, and inputEnd its end.
	input    chan *linkv1.CallBytes
	inputEnd chan *linkv1.CallEnd
	overrun  bool
	socket   bool
	room     bool
}

// addCredit lets the runner send more chunks. Credit beyond the window is ignored.
func (c *call) addCredit(chunks uint32) {
	if chunks < 1 || chunks > creditWindow {
		return
	}
	c.mu.Lock()
	c.window = min(c.window+int(chunks), creditWindow)
	c.mu.Unlock()
	select {
	case c.credited <- struct{}{}:
	default:
	}
}

// receiveBytes queues a chunk of the server. A server that sends more than its window ends the call.
func (c *call) receiveBytes(chunk *linkv1.CallBytes) {
	select {
	case c.input <- chunk:
	default:
		c.mu.Lock()
		c.overrun = true
		c.mu.Unlock()
		c.cancel()
	}
}

// receiveEnd ends the server's bytes of a call, or the call itself when it takes no bytes.
func (c *call) receiveEnd(end *linkv1.CallEnd) {
	select {
	case c.inputEnd <- end:
	default:
	}
	if c.room || c.socket || end.GetError() != nil {
		c.cancel()
	}
}

// sendBytes sends data as chunks from offset, each after the server's credit allows it. It fails
// when the stream fails, the call ends, or no credit came for the idle time.
func (c *call) sendBytes(offset uint64, data []byte) error {
	for len(data) > 0 {
		size := min(len(data), ChunkBytes)
		frame := &linkv1.ServeRequest{Up: &linkv1.ServeRequest_Bytes{Bytes: &linkv1.CallBytes{CallId: c.id, Offset: offset, Data: data[:size]}}}
		if err := c.sendChunk(frame); err != nil {
			return err
		}
		offset += uint64(size)
		data = data[size:]
	}
	return nil
}

// sendChunk spends one credit on a bounded frame of a long call.
func (c *call) sendChunk(frame *linkv1.ServeRequest) error {
	for {
		c.mu.Lock()
		if c.window > 0 {
			c.window--
			c.mu.Unlock()
			return c.session.send(frame)
		}
		c.mu.Unlock()
		timer := time.NewTimer(c.session.server.opts.Idle)
		select {
		case <-c.credited:
			timer.Stop()
		case <-c.ctx.Done():
			timer.Stop()
			return c.ctx.Err()
		case <-timer.C:
			return errIdle
		}
	}
}

var errIdle = errors.New("serve: the call carried no bytes in time")

// receiveInput gathers the server's bytes of a call up to its CallEnd: at most limit bytes, in order
// of their offsets. It credits each chunk after it took it.
func (c *call) receiveInput(limit uint64) ([]byte, error) {
	idle := c.session.server.opts.Idle
	var data []byte
	var err error
	for {
		timer := time.NewTimer(idle)
		select {
		case chunk := <-c.input:
			timer.Stop()
			if data, err = c.take(data, chunk, limit); err != nil {
				return nil, err
			}
		case end := <-c.inputEnd:
			timer.Stop()
			// Chunks that came before the end may still wait in the queue.
			for drained := false; !drained; {
				select {
				case chunk := <-c.input:
					if data, err = c.take(data, chunk, limit); err != nil {
						return nil, err
					}
				default:
					drained = true
				}
			}
			if end.GetError() != nil {
				return nil, context.Canceled
			}
			return data, nil
		case <-c.ctx.Done():
			timer.Stop()
			c.mu.Lock()
			overrun := c.overrun
			c.mu.Unlock()
			if overrun {
				return nil, errBadInput
			}
			return nil, c.ctx.Err()
		case <-timer.C:
			return nil, errIdle
		}
	}
}

var errBadInput = errors.New("serve: the server's bytes break their rules")

// take appends one chunk of the server in the order of its offset, and credits it.
func (c *call) take(data []byte, chunk *linkv1.CallBytes, limit uint64) ([]byte, error) {
	if chunk.GetOffset() != uint64(len(data)) || len(chunk.GetData()) == 0 || len(chunk.GetData()) > ChunkBytes ||
		uint64(len(data)+len(chunk.GetData())) > limit {
		return nil, errBadInput
	}
	data = append(data, chunk.GetData()...)
	credit := &linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: c.id, Chunks: 1}}}
	if err := c.session.send(credit); err != nil {
		return nil, err
	}
	return data, nil
}

// socketInput forwards bytes only while the viewer owns the call. Credit
// follows a successful write, so an application cannot grow the input queue.
func (c *call) socketInput(socket io.Writer) {
	var offset uint64
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.inputEnd:
			return
		case chunk := <-c.input:
			data := chunk.GetData()
			if chunk.Offset != offset || len(data) == 0 || len(data) > ChunkBytes || offset+uint64(len(data)) > maxRequestBody {
				return
			}
			if _, err := socket.Write(data); err != nil {
				return
			}
			offset += uint64(len(data))
			if c.session.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: c.id, Chunks: 1}}}) != nil {
				return
			}
		}
	}
}
