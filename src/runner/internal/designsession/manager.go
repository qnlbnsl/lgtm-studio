// Package designsession keeps the runner's OpenPencil processes warm between tool calls.
package designsession

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

// ErrUnsupported means the worker declined the tool before making any edit.
var ErrUnsupported = errors.New("unsupported design tool")

// ErrChanged means the requested edit could conflict with a newer drawing.
var ErrChanged = errors.New("drawing changed")

var errClosed = errors.New("design sessions closed")

// Manager serializes calls for each checkout file. A slot stays reserved through
// process teardown, so replacing an editor never starts a third process.
type Manager struct {
	importIssue error
	command     []string
	idle        time.Duration
	ctx         context.Context
	cancel      context.CancelFunc
	closeOnce   sync.Once
	mu          sync.Mutex
	changed     chan struct{}
	active      sync.WaitGroup
	slots       [2]slot
	importSlot  chan struct{}
}

type slot struct {
	importing bool
	key       string
	busy      bool
	lastUsed  time.Time
	timer     *time.Timer

	// Only the holder of a busy slot may use its editor.
	editor       *worker
	digest       [sha256.Size]byte
	previous     [sha256.Size]byte
	actor, layer string
}

// Only the last warm snapshot has evidence of what actually changed.
// A restart, an external save or a structural change requires a fresh read.
func (s *slot) independent(base []byte, actor, tool string, args json.RawMessage) bool {
	if s.editor == nil || s.layer == "" || actor == s.actor || !bytes.Equal(s.previous[:], base) {
		return false
	}
	switch tool {
	case "update_node", "set_text", "set_text_properties", "set_text_range", "set_font", "set_layout", "set_layout_child", "set_radius", "set_fill", "set_stroke", "set_effects", "set_constraints", "set_size_limits", "set_blend_mode":
		var fields map[string]json.RawMessage
		var id string
		return json.Unmarshal(args, &fields) == nil && json.Unmarshal(fields["id"], &id) == nil && id != "" && id != s.layer
	}
	return false
}

// New takes the command of a direct, long-running JSON lines worker.
func New(command []string) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{importSlot: make(chan struct{}, 1),
		command: slices.Clone(command), idle: 2 * time.Minute,
		ctx: ctx, cancel: cancel, changed: make(chan struct{}),
	}
}

// Close interrupts active calls, wakes queued callers and reaps all workers.
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.cancel()
		for i := range m.slots {
			if t := m.slots[i].timer; t != nil {
				t.Stop()
			}
		}
		m.mu.Unlock()
		m.active.Wait()
		for i := range m.slots {
			m.slots[i].discard()
		}
	})
	return nil
}

// Call returns a snapshot only for an edit. The caller owns the checkout read and
// guarded write. A failed write or an external edit invalidates the cached graph
// when the next call supplies different bytes.
func (m *Manager) Call(ctx context.Context, key string, document []byte, actor, tool string, arguments json.RawMessage, base []byte) (json.RawMessage, []byte, error) {
	if len(m.command) == 0 || m.command[0] == "" {
		return nil, nil, errors.New("missing design worker command")
	}
	if key == "" || len(document) == 0 || len(document) > checkout.MaxDesignFileBytes {
		return nil, nil, errors.New("invalid design document")
	}
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	if len(arguments) > maxResult || !bytes.HasPrefix(bytes.TrimSpace(arguments), []byte("{")) || !json.Valid(arguments) {
		return nil, nil, errors.New("design tool arguments must be an object")
	}
	s, err := m.acquire(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	defer m.release(s)

	digest := sha256.Sum256(document)
	if s.editor != nil && (s.importing || s.editor.key != key || s.digest != digest) {
		s.discard()
	}
	canSave := len(base) > 0
	if canSave && !bytes.Equal(base, digest[:]) && !s.independent(base, actor, tool, arguments) {
		return nil, nil, ErrChanged
	}
	open := s.editor == nil
	if open {
		s.editor, err = startWorker(m.command, key)
		if err != nil {
			return nil, nil, err
		}
	}
	// Both callbacks belong to this lease. Disarm them before another actor
	// can borrow the process. A cancelled edit must never be reused.
	stopCall := context.AfterFunc(ctx, s.editor.interrupt)
	stopManager := context.AfterFunc(m.ctx, s.editor.interrupt)
	if open {
		err = s.editor.open(document)
	}
	var reply response
	if err == nil {
		reply, err = s.editor.call(actor, tool, arguments, canSave)
	}
	stopCall()
	stopManager()
	if reply.Document != nil {
		s.previous, s.actor, s.layer = digest, actor, reply.Layer
		digest = sha256.Sum256(reply.Document)
	}
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case m.ctx.Err() != nil:
		err = errClosed
	}
	// Retain the editor only after a definite refusal with no mutation.
	// Cancellation and malformed replies always discard it.
	var refusal ToolError
	if errors.Is(err, ErrUnsupported) || (reply.Unchanged && errors.As(err, &refusal)) {
		s.digest = digest
		return nil, nil, err
	}
	if err != nil {
		s.discard()
		return nil, nil, err
	}
	s.digest = digest
	return reply.Result, reply.Document, nil
}

func (s *slot) discard() {
	s.importing = false
	if s.editor != nil {
		s.editor.close()
		s.editor = nil
		s.layer = ""
	}
}

func (m *Manager) acquire(ctx context.Context, key string) (*slot, error) {
	for {
		m.mu.Lock()
		if err := ctx.Err(); err != nil {
			m.mu.Unlock()
			return nil, err
		}
		if m.ctx.Err() != nil {
			m.mu.Unlock()
			return nil, errClosed
		}
		var candidate *slot
		for i := range m.slots {
			s := &m.slots[i]
			// When this key is busy, wait even if the other slot is free.
			if s.key == key {
				candidate = s
				break
			}
			if !s.busy && (candidate == nil || s.lastUsed.Before(candidate.lastUsed)) {
				candidate = s
			}
		}
		if candidate != nil && !candidate.busy {
			if candidate.timer != nil {
				candidate.timer.Stop()
			}
			candidate.busy = true
			candidate.key = key
			m.active.Add(1)
			m.mu.Unlock()
			return candidate, nil
		}
		changed := m.changed
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-m.ctx.Done():
			return nil, errClosed
		case <-changed:
		}
	}
}

func (m *Manager) release(s *slot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.active.Done()
	s.busy = false
	if s.editor == nil {
		*s = slot{}
	} else if m.ctx.Err() == nil {
		now := time.Now()
		s.lastUsed = now
		s.timer = time.AfterFunc(m.idle, func() { m.expire(s, now) })
	}
	close(m.changed)
	m.changed = make(chan struct{})
}

func (m *Manager) expire(s *slot, lastUsed time.Time) {
	m.mu.Lock()
	// A timer already firing when a new call took this slot may be stale.
	if m.ctx.Err() != nil || s.busy || s.lastUsed != lastUsed {
		m.mu.Unlock()
		return
	}
	s.busy = true
	m.active.Add(1)
	m.mu.Unlock()
	s.discard()
	m.release(s)
}
