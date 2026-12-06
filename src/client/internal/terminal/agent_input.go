package terminal

import (
	"slices"
	"time"
)

// RefuseInput drops the keys of every attachment while refuse is true, and takes them again when
// it is false. The keeper's own Write still reaches the program. A change of an interactive agent
// to the ACP mode refuses keys while the keeper waits for the program's idle moment (rule 4 of the
// interactive parity design). The gate turns between two writes: once RefuseInput returns, no key
// of an attachment is on its way to the program, and LastInput names the last one that reached it.
// Keys that a delivery's hold kept back were taken before the gate closed, so they reach the
// program before RefuseInput returns, and the hold ends.
func (h *AgentHost) RefuseInput(refuse bool) {
	h.k.agent.inputMu.Lock()
	defer h.k.agent.inputMu.Unlock()
	if refuse {
		h.k.flushHeldKeys(true)
	}
	h.k.agent.refused.Store(refuse)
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

// heldKeysLimit bounds the keys held while waiting for a receipt. Keys beyond it end that hold
// early and reach the program in order.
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
	return h.finish(false)
}

func (h *InputHold) finish(discard bool) bool {
	if h == nil {
		return false
	}
	a := h.k.agent
	a.holdMu.Lock()
	if a.hold != h {
		a.holdMu.Unlock()
		return false
	}
	a.endHoldLocked()
	if discard {
		a.heldKeys, a.heldBytes = nil, 0
	}
	a.holdMu.Unlock()
	if !discard {
		go func() {
			a.inputMu.Lock()
			defer a.inputMu.Unlock()
			h.k.flushHeldKeys(false)
		}()
	}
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

// holdKeys queues owner input. During the paste, input may queue without the input lock, which
// the keeper holds through the Return or erasure. Only later can a full queue end the hold.
func (k *keeper) holdKeys(data []byte, pastingOnly bool) bool {
	a := k.agent
	a.holdMu.Lock()
	hold := a.hold
	if hold != nil && (hold.timer == nil || !pastingOnly && a.heldBytes+len(data) <= heldKeysLimit) {
		a.heldKeys = append(a.heldKeys, slices.Clone(data))
		a.heldBytes += len(data)
		a.holdMu.Unlock()
		return true
	}
	a.holdMu.Unlock()
	if hold != nil && !pastingOnly {
		k.flushHeldKeys(true)
	}
	return false
}

func (a *agentTerminal) endHoldLocked() {
	if h := a.hold; h != nil {
		a.hold = nil
		if h.timer != nil {
			h.timer.Stop()
		}
		close(h.done)
	}
}

// flushHeldKeys writes the keys that a hold kept back, in order, once no hold lasts, or at once when
// force is true, which also ends the hold. The input lock is held.
func (k *keeper) flushHeldKeys(force bool) {
	a := k.agent
	a.holdMu.Lock()
	if a.hold != nil && !force {
		a.holdMu.Unlock()
		return
	}
	a.endHoldLocked()
	keys := a.heldKeys
	a.heldKeys, a.heldBytes = nil, 0
	a.holdMu.Unlock()
	for _, data := range keys {
		k.writeOwnerKeys(data)
	}
}
