package terminals

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// ringBytes is how much of a terminal's latest output the server keeps in memory, as the
	// machine does. Nothing of it reaches a disk or a log.
	ringBytes = 64 << 10
	// retryWait is how long the pump of a terminal waits after a failed attachment before it tries
	// again on the same service stream.
	retryWait = time.Second
	// closeEndWait is how long a close waits for the machine's end of the shell, which carries its
	// exit code, before it ends the terminal without one.
	closeEndWait = 2 * time.Second
)

// live is a terminal that the server holds in memory: the output that it keeps, the pages that
// are attached, the input holder of an owner shell, and the open call of its machine.
type live struct {
	viewMu       sync.Mutex
	viewOwner    string // protected by viewMu
	s            *Service
	id           string
	machineID    string
	machineShell bool
	agentID      *string

	mu sync.Mutex
	// ring holds the latest output; start is the output offset of its first byte.
	ring  []byte
	start uint64
	// synced is true once the server knows the machine's offsets, after the first open or
	// attachment of this server process.
	synced          bool
	viewport        agentViewport
	shellContext    *lgtmv1.OwnerShellContext
	contextSequence uint64
	pages           map[string]*attachment
	holder          string
	lastWriter      string
	ownerRevision   int64
	ended           bool
	exitCode        *int32
	// closing is true when the terminal must be closed on its machine when the machine connects.
	closing bool
	call    *machinecalls.Long
	// wake closes on every change, and a new one takes its place.
	wake chan struct{}
	idle *time.Timer
	// endedCh closes when the terminal ended.
	endedCh chan struct{}

	// inputMu serializes writes and agent resizes. agentSize is the last confirmed size.
	inputMu   sync.Mutex
	agentSize terminalSize
}

func newLive(s *Service, r record) *live {
	t := &live{
		s: s, id: r.id, machineID: r.machineID, machineShell: r.placeKind == "machine" && r.agentID == nil, agentID: r.agentID, ownerRevision: r.ownerRevision, pages: make(map[string]*attachment),
		wake: make(chan struct{}), endedCh: make(chan struct{}), closing: r.state == stateClosing,
	}
	// A terminal without a page ends after the idle limit; the first page stops the clock.
	t.idle = time.AfterFunc(s.limits.Idle, t.idleEnd)
	if t.agentID != nil {
		t.idle.Stop()
	}
	return t
}

// changed wakes every page. The caller holds mu.
func (t *live) changed() {
	close(t.wake)
	t.wake = make(chan struct{})
}

func (t *live) end() uint64 { return t.start + uint64(len(t.ring)) }

// attachOffset is the offset from which the server needs output after a new service stream: what
// follows its ring, or the machine's oldest output when the server has none yet.
func (t *live) attachOffset() (uint64, uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.synced {
		return 0, t.viewport.requested
	}
	return t.end(), t.viewport.requested
}

// sync takes the machine's offsets after an open or an attachment from requested. The machine sends
// output from the later of requested and its oldest offset. Output that the machine no longer
// keeps is lost, and the ring starts again where the machine's output starts.
func (t *live) sync(requested uint64, offsets *linkv1.TerminalOpened) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.syncLocked(requested, offsets)
}

func (t *live) syncLocked(requested uint64, offsets *linkv1.TerminalOpened) {
	from := max(requested, offsets.GetOldestOffset())
	if !t.synced || from > t.end() || offsets.GetNextOffset() < t.end() {
		t.ring = nil
		t.start = from
	}
	t.synced = true
	t.changed()
}

// add keeps a piece of output. A piece that overlaps the ring keeps only its new part, and a piece
// after a gap starts the ring again.
func (t *live) add(offset uint64, data []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	end := t.end()
	switch {
	case offset > end:
		t.ring = nil
		t.start = offset
	case offset < end:
		if end-offset >= uint64(len(data)) {
			return
		}
		data = data[end-offset:]
	}
	t.ring = append(t.ring, data...)
	keep := ringBytes
	if t.agentID != nil {
		keep += int(t.viewport.end - t.viewport.from)
	}
	if excess := len(t.ring) - keep; excess > 0 {
		t.ring = append(t.ring[:0:0], t.ring[excess:]...)
		t.start += uint64(excess)
	}
	t.changed()
}

func (t *live) setCall(call *machinecalls.Long) {
	t.mu.Lock()
	t.call = call
	t.mu.Unlock()
}

func (t *live) currentCall() *machinecalls.Long {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.call
}

// finish ends the terminal: its record, its pages and its timer. It is safe to call more than once.
func (t *live) finish(exitCode *int32) {
	t.mu.Lock()
	if t.ended {
		t.mu.Unlock()
		return
	}
	t.ended = true
	t.exitCode = exitCode
	if t.shellContext.GetCommand() != "" {
		t.shellContext = &lgtmv1.OwnerShellContext{
			Directory: t.shellContext.GetDirectory(), GitRef: t.shellContext.GetGitRef(),
		}
	}
	t.idle.Stop()
	close(t.endedCh)
	t.changed()
	t.mu.Unlock()
	t.s.forget(t)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.s.life), 10*time.Second)
	defer cancel()
	_ = t.s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := setState(ctx, tx, t.id, stateEnded, exitCode)
		return err
	})
}

// pump carries the machine's output into the ring for as long as the terminal lives. When its
// service stream ends, it waits for the next one and attaches the terminal again from the offset
// that the server has. A terminal that the machine no longer holds ends.
func (t *live) pump(ctx context.Context, call *machinecalls.Long) {
	for {
		if call == nil {
			call = t.reattach(ctx)
			if call == nil {
				return
			}
		}
		t.setCall(call)
		for {
			piece, err := call.Next(ctx)
			if err != nil {
				break
			}
			if piece.End {
				call.Close()
				t.setCall(nil)
				t.finish(piece.ExitCode)
				return
			}
			if piece.TerminalContext != nil {
				t.admitContext(call, piece.TerminalContext)
				continue
			}
			t.add(piece.Offset, piece.Data)
		}
		call.Close()
		t.setCall(nil)
		call = nil
		if ctx.Err() != nil {
			return
		}
	}
}

// reattach waits for a service stream of the machine and attaches the terminal on it. A terminal
// that must be closed is closed instead. It returns nil when the terminal ended or ctx ended.
func (t *live) reattach(ctx context.Context) *machinecalls.Long {
	for {
		if err := t.s.hub.WaitOnline(ctx, t.machineID); err != nil {
			return nil
		}
		t.mu.Lock()
		ended, closing := t.ended, t.closing
		t.mu.Unlock()
		if ended {
			return nil
		}
		if closing {
			if t.closeOnMachine(ctx) == nil {
				t.finish(nil)
				return nil
			}
		} else {
			offset, viewport := t.attachOffset()
			call, reply, err := t.s.hub.Open(ctx, t.machineID, &linkv1.MachineCall{Kind: &linkv1.MachineCall_AttachTerminal{
				AttachTerminal: &linkv1.AttachTerminal{TerminalId: t.id, Offset: offset}}})
			switch {
			case err == nil && reply.GetError() == nil:
				if t.acceptViewportCall(call, offset, viewport, reply.GetAttachTerminal()) {
					return call
				}
				call.Close()
				continue
			case err == nil && reply.GetError().GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
				// The agent keeper can be registered after its service stream reconnects.
				if t.agentID == nil || t.agentTerminalEnded(ctx) {
					t.finish(nil)
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(retryWait):
		}
	}
}

// closeOnMachine asks the machine to close the shell. A machine that no longer holds it counts as
// closed.
func (t *live) closeOnMachine(ctx context.Context) error {
	result, err := t.s.hub.Call(ctx, t.machineID, machinecalls.Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_CloseTerminal{
		CloseTerminal: &linkv1.CloseTerminal{TerminalId: t.id}}}})
	if err != nil {
		return err
	}
	if failure := result.Reply.GetError(); failure != nil && failure.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		return machineError(failure)
	}
	return nil
}

// close ends the terminal on its machine. While the machine is offline, the terminal shows as
// ended and the server closes the shell when the machine connects.
func (t *live) close(ctx context.Context) error {
	t.mu.Lock()
	if t.ended {
		t.mu.Unlock()
		return nil
	}
	t.mu.Unlock()
	if t.s.hub.Online(t.machineID) {
		err := t.closeOnMachine(ctx)
		if err == nil {
			// The end of the open call carries the exit code; without it the terminal ends anyway.
			select {
			case <-t.endedCh:
			case <-time.After(closeEndWait):
				t.finish(nil)
			}
			return nil
		}
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodeUnavailable {
			return err
		}
	}
	t.mu.Lock()
	t.closing = true
	t.idle.Stop()
	t.mu.Unlock()
	return t.s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := setState(ctx, tx, t.id, stateClosing, nil)
		return err
	})
}

// idleEnd closes a terminal that no page attached to within the idle limit.
func (t *live) idleEnd() {
	t.mu.Lock()
	quiet := t.agentID == nil && len(t.pages) == 0 && !t.ended && !t.closing
	t.mu.Unlock()
	if !quiet || t.s.life.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(t.s.life, 30*time.Second)
	defer cancel()
	_ = t.close(ctx)
}

// attachment is one page attached to a terminal.
type attachment struct {
	id string
	t  *live

	// The fields below belong to the terminal's mu.
	cursor       uint64
	viewport     uint64
	sentAttached bool
	holds        bool
	sentEnd      bool
	sentContext  *lgtmv1.OwnerShellContext
	size         terminalSize
	// sequence is the last input of the page that reached the machine.
	sequence uint64
}

// attach adds a page to a terminal. The page holds the input when no page does.
func (s *Service) attach(ctx context.Context, id string, offset uint64) (*attachment, error) {
	t, err := s.liveTerminal(ctx, id)
	if err != nil {
		return nil, err
	}
	attachID, err := store.NewID()
	if err != nil {
		return nil, err
	}
	a := &attachment{id: attachID, t: t, cursor: offset}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceEnded)
	}
	t.pages[a.id] = a
	if t.agentID != nil {
		t.requestViewport(a)
	}
	if t.holder == "" && t.agentID == nil {
		t.holder = a.id
	}
	t.idle.Stop()
	return a, nil
}

// next returns the page's next change: the attachment first, once the server knows the machine's
// offsets, then the holder of the input when it changed, output from the page's offset, and the
// end. After the end it returns io.EOF.
func (a *attachment) next(ctx context.Context) (*lgtmv1.AttachTerminalResponse, error) {
	t := a.t
	for {
		t.mu.Lock()
		switch {
		case !a.sentAttached && (t.synced && t.viewport.opened >= a.viewport || t.ended):
			a.sentAttached = true
			a.holds = t.holder == a.id
			a.cursor = min(max(a.cursor, t.start), t.end())
			oldest := t.start
			if a.viewport != 0 && t.viewport.opened >= a.viewport {
				oldest = max(oldest, t.viewport.from)
				a.cursor = oldest
			}
			a.sentContext = t.shellContext
			t.mu.Unlock()
			return &lgtmv1.AttachTerminalResponse{Change: &lgtmv1.AttachTerminalResponse_Attached{Attached: &lgtmv1.TerminalAttached{
				AttachId: a.id, HoldsInput: a.holds, OldestOffset: oldest, OwnerShellContext: a.sentContext}}}, nil
		case !a.sentAttached:
		case a.holds != (t.holder == a.id):
			a.holds = t.holder == a.id
			t.mu.Unlock()
			return &lgtmv1.AttachTerminalResponse{Change: &lgtmv1.AttachTerminalResponse_HoldsInput{HoldsInput: a.holds}}, nil
		case a.sentContext != t.shellContext:
			a.sentContext = t.shellContext
			t.mu.Unlock()
			return &lgtmv1.AttachTerminalResponse{Change: &lgtmv1.AttachTerminalResponse_OwnerShellContext{
				OwnerShellContext: a.sentContext}}, nil
		case a.cursor < t.end():
			// Output that left the ring is lost; the page sees the gap in the offsets.
			a.cursor = max(a.cursor, t.start)
			from := a.cursor - t.start
			size := min(uint64(len(t.ring))-from, machinecalls.ChunkBytes)
			data := append([]byte(nil), t.ring[from:from+size]...)
			offset := a.cursor
			a.cursor += size
			t.mu.Unlock()
			return &lgtmv1.AttachTerminalResponse{Change: &lgtmv1.AttachTerminalResponse_Output{Output: &lgtmv1.TerminalOutput{
				Offset: offset, Data: data}}}, nil
		case t.ended && !a.sentEnd:
			a.sentEnd = true
			code := t.exitCode
			t.mu.Unlock()
			return &lgtmv1.AttachTerminalResponse{Change: &lgtmv1.AttachTerminalResponse_End{End: &lgtmv1.TerminalEnd{ExitCode: code}}}, nil
		case a.sentEnd:
			t.mu.Unlock()
			return nil, io.EOF
		}
		wake := t.wake
		t.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
}

// leave removes the page. A page that held the input frees it, and the last page to leave starts
// the idle limit.
func (a *attachment) leave() {
	t := a.t
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.pages[a.id]; !ok {
		return
	}
	delete(t.pages, a.id)
	if t.holder == a.id {
		t.clearView(a.id)
		t.holder = ""
	}
	if t.agentID == nil && len(t.pages) == 0 && !t.ended {
		t.idle.Reset(t.s.limits.Idle)
	}
	t.changed()
}

// inputPage checks that an attached page may write. Only owner shells have a holder.
func (t *live) inputPage(attachID string) (*attachment, error) {
	a := t.pages[attachID]
	switch {
	case t.ended:
		return nil, refuse(connect.CodeFailedPrecondition, sentenceEnded)
	case a == nil:
		return nil, refuse(connect.CodeNotFound, sentenceNotAttached)
	case t.agentID != nil && t.ownerRevision <= 0:
		return nil, refuse(connect.CodeFailedPrecondition, sentenceAgentInputClosed)
	case t.agentID == nil && t.holder != attachID:
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNotHolder)
	}
	return a, nil
}

// write passes a page's input to the machine in the order of its sequence. A repeated sequence is
// dropped, and a sequence that comes early waits for the ones before it.
func (t *live) write(ctx context.Context, attachID string, sequence uint64, data []byte) error {
	deadline := time.NewTimer(t.s.limits.InputOrder)
	defer deadline.Stop()
	var grant int64
	for {
		t.mu.Lock()
		a, err := t.inputPage(attachID)
		if err != nil {
			t.mu.Unlock()
			return err
		}
		if grant == 0 {
			grant = t.ownerRevision
		}
		if grant != t.ownerRevision {
			t.mu.Unlock()
			return refuse(connect.CodeFailedPrecondition, sentenceAgentInputClosed)
		}
		last, wake := a.sequence, t.wake
		t.mu.Unlock()
		if sequence <= last {
			return nil
		}
		if sequence == last+1 {
			break
		}
		select {
		case <-wake:
		case <-deadline.C:
			return refuse(connect.CodeAborted, sentenceOutOfOrder)
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	t.inputMu.Lock()
	defer t.inputMu.Unlock()
	var size terminalSize
	err := t.withAgentInput(ctx, func(ctx context.Context) error {
		t.mu.Lock()
		a, err := t.inputPage(attachID)
		if err != nil {
			t.mu.Unlock()
			return err
		}
		if grant != t.ownerRevision {
			t.mu.Unlock()
			return refuse(connect.CodeFailedPrecondition, sentenceAgentInputClosed)
		}
		if sequence <= a.sequence {
			t.mu.Unlock()
			return nil
		}
		call := t.call
		t.mu.Unlock()
		if call == nil {
			return machinecalls.NotConnected()
		}
		if err := call.Write(ctx, data); err != nil {
			return err
		}
		t.mu.Lock()
		a.sequence = sequence
		if t.agentID != nil {
			t.lastWriter = a.id
			size = a.size
		}
		t.changed()
		t.mu.Unlock()
		return nil
	})
	// A resize refusal cannot undo the input that already reached the machine.
	if err == nil && size.cols != 0 {
		ctx, cancel := context.WithTimeout(ctx, t.s.limits.InputOrder)
		defer cancel()
		_ = t.resizeAgent(ctx, size)
	}
	return err
}

// takeOver gives the input to a page.
func (t *live) takeOver(attachID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return refuse(connect.CodeFailedPrecondition, sentenceEnded)
	}
	if t.pages[attachID] == nil {
		return refuse(connect.CodeNotFound, sentenceNotAttached)
	}
	if t.agentID != nil {
		return refuse(connect.CodeFailedPrecondition, "The agent's terminal takes keys from every attached page.")
	}
	if t.holder != attachID {
		t.clearView(t.holder)
		t.holder = attachID
		t.changed()
	}
	return nil
}

// Called with mu held. Never wait on a machine while holding the input lock.
// An arriving report from a new holder supersedes the old clear.
func (t *live) clearView(holder string) {
	if !t.machineShell || holder == "" {
		return
	}
	go func() {
		t.viewMu.Lock()
		defer t.viewMu.Unlock()
		if t.viewOwner != holder {
			return
		}
		t.viewOwner = ""
		ctx, cancel := context.WithTimeout(t.s.life, 3*time.Second)
		defer cancel()
		_, _ = t.sendView(ctx, nil)
	}()
}
