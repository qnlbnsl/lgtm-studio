package terminal

import (
	"slices"
	"time"
)

// RefuseInput closes or opens admission of attachment input between writes. A delivery's hold
// stays active, and the keys already accepted reach the program when it ends.
func (h *AgentHost) RefuseInput(refuse bool) {
	h.k.agent.inputMu.Lock()
	defer h.k.agent.inputMu.Unlock()
	h.k.agent.refused.Store(refuse)
}

// InputHeld reports a delivery that holds input or keys that are still waiting to be written.
func (h *AgentHost) InputHeld() bool {
	a := h.k.agent
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	return a.hold != nil || len(a.heldKeys) != 0
}

// InputRefused says whether the keys of attachments are dropped now.
func (h *AgentHost) InputRefused() bool {
	return h.k.agent.refused.Load()
}

// LastInput is the time when the keys of an attachment last reached the program, or the zero time.
func (h *AgentHost) LastInput() time.Time {
	if at := h.k.agent.lastInput.Load(); at != 0 {
		return time.Unix(0, at)
	}
	return time.Time{}
}

// The hold of the owner's keys during a delivery (the section "Delivery receipt" of
// docs/specs/2026-12-04-interactive-parity-design.md). The keeper takes turns with the owner: from
// the moment it decides to paste a prompt until the program's prompt hook names it, or until the
// keeper gives the delivery up, every key of an attachment waits, in order, and reaches the program
// right after. A prompt hook during a hold is therefore never a prompt that the owner typed during
// it. A resize and the other frames are not held.

// heldKeysLimit bounds the queue. An input frame that would exceed it waits for the hold to end.
const heldKeysLimit = 1 << 20

// InputHold is the hold of one delivery. The terminal's hold mutex guards its timer.
type InputHold struct {
	k     *keeper
	done  chan struct{}
	timer *time.Timer
}

// Release ends this hold if it is still active. A caller can claim a receipt by successfully
// releasing its hold. This method may run under any caller lock.
func (h *InputHold) Release() bool {
	if h == nil {
		return false
	}
	a := h.k.agent
	a.holdMu.Lock()
	if a.hold != h {
		a.holdMu.Unlock()
		return false
	}
	a.hold = nil
	if h.timer != nil {
		h.timer.Stop()
	}
	close(h.done)
	a.holdMu.Unlock()
	go func() {
		a.inputMu.Lock()
		defer a.inputMu.Unlock()
		h.k.flushHeldKeys()
	}()
	return true
}

// Done closes when this hold ends, whether or not a receipt claimed it.
func (h *InputHold) Done() <-chan struct{} { return h.done }

// Holding says whether this hold still keeps the owner's keys back.
func (h *InputHold) Holding() bool {
	if h == nil {
		return false
	}
	select {
	case <-h.done:
		return false
	default:
		return true
	}
}

// beginHold starts a hold before the keeper writes a paste. The input lock is held.
func (k *keeper) beginHold() *InputHold {
	a := k.agent
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	if a.hold != nil {
		return nil
	}
	h := &InputHold{k: k, done: make(chan struct{})}
	a.hold = h
	return h
}

// awaitReceipt starts the deadline after the keeper writes Return, when the paste is no longer
// awaiting a decision to submit or erase it.
func (h *InputHold) awaitReceipt(limit time.Duration) {
	a := h.k.agent
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	h.timer = time.AfterFunc(limit, func() { h.Release() })
}

// holdKeys queues input if there is room. An earlier caller can queue during the paste without
// the input lock. With the input lock held, the caller takes the active hold's end as backpressure.
func (k *keeper) holdKeys(data []byte, pastingOnly bool) (queued bool, wait <-chan struct{}) {
	a := k.agent
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	h := a.hold
	if h == nil || pastingOnly && (h.timer != nil || a.refused.Load()) {
		return false, nil
	}
	if len(data) > heldKeysLimit-a.heldBytes {
		return false, h.done
	}
	a.heldKeys = append(a.heldKeys, slices.Clone(data))
	a.heldBytes += len(data)
	return true, nil
}

// flushHeldKeys writes all accepted keys once the hold ends. The input lock is held.
func (k *keeper) flushHeldKeys() {
	a := k.agent
	a.holdMu.Lock()
	if a.hold != nil {
		a.holdMu.Unlock()
		return
	}
	keys := a.heldKeys
	a.holdMu.Unlock()
	for _, data := range keys {
		k.writeOwnerKeys(data)
	}
	a.holdMu.Lock()
	a.heldKeys, a.heldBytes = nil, 0
	a.holdMu.Unlock()
}
