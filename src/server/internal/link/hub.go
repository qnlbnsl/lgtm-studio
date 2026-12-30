package link

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
)

var ErrSuperseded = errors.New("A newer connection of this machine replaced this one.")

// Hub tracks stream candidates and the latest committed admission for each machine.
type Hub struct {
	mu       sync.Mutex
	machines map[string]*hubMachine
	tokens   map[[sha256.Size]byte]*Handle
}

type hubMachine struct {
	gate          chan struct{}
	users         int
	handles       map[*Handle]struct{}
	current       *Handle
	generation    int64
	admitting     *Handle
	removed       bool
	removedStream *string
}

type Handle struct {
	machineID, streamID string
	machine             *hubMachine
	ctx                 context.Context
	cancel              context.CancelCauseFunc
	wake                chan struct{}
	admissionMark       uint64
	replayThrough       uint64
	reset               bool
	firstFramePending   bool
	// needsUpdate tells that the runner reported another program than this server hands out. An
	// approved runner then replaces its program and restarts instead of working on this stream.
	needsUpdate            bool
	verifiesActionWorkflow bool
	// fetchesMergeCommit tells that the runner obeys fetch_only instead of merging.
	fetchesMergeCommit    bool
	scopesPreviewPackages bool
	verifiesFoundPreviews bool
	started, finished     bool
	watchedBeforeWelcome  bool
	tokenHash             [sha256.Size]byte
	hasToken              bool
}

func NewHub() *Hub {
	return &Hub{machines: make(map[string]*hubMachine), tokens: make(map[[sha256.Size]byte]*Handle)}
}

func (h *Hub) Track(machineID, streamID string, ctx context.Context, cancel context.CancelCauseFunc) *Handle {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[machineID]
	if m == nil {
		m = &hubMachine{gate: make(chan struct{}, 1), handles: make(map[*Handle]struct{})}
		h.machines[machineID] = m
	}
	handle := &Handle{machineID: machineID, streamID: streamID, machine: m, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1)}
	m.handles[handle] = struct{}{}
	return handle
}

// enter keeps the machine record alive for the entire gate operation.
func (h *Hub) enter(ctx context.Context, handle *Handle) (func(), error) {
	m := handle.machine
	h.mu.Lock()
	if _, ok := m.handles[handle]; !ok {
		h.mu.Unlock()
		return nil, ErrNotCurrent
	}
	m.users++
	h.mu.Unlock()

	release := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		m.users--
		h.forgetIdle(handle.machineID, m)
	}
	select {
	case m.gate <- struct{}{}:
		leave := func() { <-m.gate; release() }
		if err := context.Cause(ctx); err != nil {
			leave()
			return nil, err
		}
		h.mu.Lock()
		_, tracked := m.handles[handle]
		h.mu.Unlock()
		if !tracked {
			leave()
			return nil, ErrNotCurrent
		}
		return leave, nil
	case <-ctx.Done():
		release()
		return nil, context.Cause(ctx)
	}
}

func (h *Hub) forgetIdle(id string, m *hubMachine) {
	if m.users == 0 && len(m.handles) == 0 {
		delete(h.machines, id)
	}
}

func (h *Hub) Admit(handle *Handle, commit func() (int64, bool, error)) error {
	leave, err := h.enter(handle.ctx, handle)
	if err != nil {
		return err
	}
	defer leave()
	m := handle.machine
	h.mu.Lock()
	defer h.mu.Unlock()
	m.admitting = handle
	defer func() {
		m.admitting = nil
		m.cancelRemoved()
	}()
	generation, unknown, err := func() (int64, bool, error) {
		h.mu.Unlock()
		// Reacquire the mutex for publication and for cleanup if commit panics.
		defer h.mu.Lock()
		return commit()
	}()
	if unknown {
		if m.current != nil {
			m.current.cancel(errDatabaseUnavailable)
			h.revokeToken(m.current)
		}
		m.current = nil
		return errDatabaseUnavailable
	}
	if err != nil {
		return err
	}
	if generation <= m.generation {
		return ErrSuperseded
	}
	if m.current != nil && m.current != handle {
		m.current.cancel(ErrSuperseded)
		h.revokeToken(m.current)
	}
	m.generation = generation
	_, tracked := m.handles[handle]
	m.current = nil
	if tracked {
		m.current = handle
	}
	return nil
}

func (h *Hub) BeginWelcome(handle *Handle) error {
	return h.beginWelcome(handle, "")
}

// beginWelcome publishes the credential immediately before the write that can reveal it.
func (h *Hub) beginWelcome(handle *Handle, token string) error {
	leave, err := h.enter(handle.ctx, handle)
	if err != nil {
		return err
	}
	defer leave()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := context.Cause(handle.ctx); err != nil {
		return err
	}
	if handle.machine.current != handle || handle.started {
		return ErrNotCurrent
	}
	handle.started = true
	if token != "" {
		handle.tokenHash = sha256.Sum256([]byte(token))
		handle.hasToken = true
		h.tokens[handle.tokenHash] = handle
	}
	return nil
}

// revokeToken forgets a credential while the caller holds the hub mutex.
func (h *Hub) revokeToken(handle *Handle) {
	if handle.hasToken {
		delete(h.tokens, handle.tokenHash)
		handle.hasToken = false
	}
}

func (h *Hub) connectionForToken(hash [sha256.Size]byte) *Handle {
	h.mu.Lock()
	defer h.mu.Unlock()
	handle := h.tokens[hash]
	if handle == nil || handle.machine.current != handle || handle.machine.removed || handle.ctx.Err() != nil {
		return nil
	}
	return handle
}

func (h *Hub) FinishWelcome(handle *Handle) {
	h.finishWelcome(handle)
}

func (h *Hub) finishWelcome(handle *Handle) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := handle.machine
	if m.current == handle && handle.started {
		handle.finished = true
		m.cancelRemoved()
		return handle.watchedBeforeWelcome && handle.ctx.Err() == nil
	}
	return false
}

func (h *Hub) Unregister(handle *Handle) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := handle.machine
	if _, ok := m.handles[handle]; !ok {
		return
	}
	delete(m.handles, handle)
	if m.current == handle {
		m.current = nil
	}
	h.revokeToken(handle)
	h.forgetIdle(handle.machineID, m)
}

func (h *Hub) Holds(machineID, streamID string) bool {
	return h.holds(machineID, streamID, false)
}

// needsUpdate reports whether the runner of a current stream has to replace its program.
func (h *Hub) needsUpdate(machineID, streamID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[machineID]
	return m != nil && m.current != nil && m.current.streamID == streamID && m.current.needsUpdate
}

// SupportsFoundPreviews also covers saved repository commands, which are
// offered without asking the runner to scan the checkout.
func (s *State) SupportsFoundPreviews(machineID string) bool {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[machineID]
	return m != nil && !m.removed && m.current != nil && m.current.ctx.Err() == nil && m.current.finished && m.current.verifiesFoundPreviews
}

// Online reports a current admitted agent-command connection.
func (h *Hub) Online(machineID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[machineID]
	return m != nil && !m.removed && m.current != nil && m.current.ctx.Err() == nil && m.current.finished
}

func (h *Hub) holds(machineID, streamID string, watching bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.machines[machineID]
	if m == nil || m.removed {
		return false
	}
	candidate := m.current
	if m.admitting != nil {
		// A watch selects its stream from the database snapshot.
		if !watching {
			return false
		}
		if m.admitting.streamID == streamID {
			candidate = m.admitting
		}
	}
	if candidate == nil || candidate.streamID != streamID || candidate.ctx.Err() != nil {
		return false
	}
	if watching && !candidate.finished {
		// The watch needs another saved reference after it sees the admission without liveness.
		candidate.watchedBeforeWelcome = true
	}
	return candidate.finished
}

func (h *Hub) Wake(machineID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.machines[machineID]; m != nil {
		m.signal()
	}
}

func (h *Hub) WakeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.machines {
		m.signal()
	}
}

func (m *hubMachine) signal() {
	if m.current != nil {
		select {
		case m.current.wake <- struct{}{}:
		default:
		}
	}
}

func (h *Hub) EndRemoved(machineID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.machines[machineID]; m != nil {
		m.removed = true
		if m.current != nil {
			h.revokeToken(m.current)
		}
		m.cancelRemoved()
	}
}

// recordRemoval remembers the stream selected by the removal transaction.
// Only a confirmed registry miss may use this value because the removal could roll back.
func (h *Hub) recordRemoval(machineID, streamID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.machines[machineID]; m != nil {
		m.removedStream = &streamID
	}
}

func (h *Hub) removalCause(ctx context.Context, handle *Handle) error {
	h.mu.Lock()
	removedStream, started := handle.machine.removedStream, handle.started
	h.mu.Unlock()
	if removedStream != nil && started {
		if *removedStream != handle.streamID {
			return ErrSuperseded
		}
		return ErrUnknownMachine
	}
	leave, err := h.enter(ctx, handle)
	if err != nil {
		return err
	}
	leave()
	return ErrUnknownMachine
}

func (m *hubMachine) cancelRemoved() {
	if m.removed && m.admitting == nil && m.current != nil && m.current.finished {
		m.current.cancel(ErrUnknownMachine)
	}
}

func (h *Handle) Wake() <-chan struct{} { return h.wake }
