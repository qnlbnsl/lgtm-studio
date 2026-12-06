package terminal

import (
	"slices"
	"sync"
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

// heldKeysLimit bounds the keys that one hold keeps back. Keys beyond it end the hold early, and all
// of them reach the program in order, so that no key is dropped.
const heldKeysLimit = 1 << 20

// InputHold is the hold of one delivery. Its end is idempotent.
type InputHold struct {
	k     *keeper
	once  sync.Once
	timer *time.Timer
}

// Release ends the hold, and the keys that it kept back reach the program. It takes no lock that a
// writer of the program's input holds while it waits, so it may run under any lock of the keeper's
// caller. The keys are written by a writer of their own, and every later write to the program
// writes them first.
func (h *InputHold) Release() {
	if h == nil {
		return
	}
	h.once.Do(func() {
		a := h.k.agent
		a.holdMu.Lock()
		if a.hold == h {
			a.hold = nil
		}
		a.holdMu.Unlock()
		if h.timer != nil {
			h.timer.Stop()
		}
		go func() {
			a.inputMu.Lock()
			defer a.inputMu.Unlock()
			h.k.flushHeldKeys(false)
		}()
	})
}

// Holding says whether this hold still keeps the owner's keys back.
func (h *InputHold) Holding() bool {
	if h == nil {
		return false
	}
	a := h.k.agent
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	return a.hold == h
}

// beginHold starts the hold of a delivery, which ends by itself after limit. It returns nil when an
// earlier hold has not ended. The input lock is held.
func (k *keeper) beginHold(limit time.Duration) *InputHold {
	a := k.agent
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	if a.hold != nil {
		return nil
	}
	h := &InputHold{k: k}
	a.hold = h
	h.timer = time.AfterFunc(limit, h.Release)
	return h
}

// holdKeys keeps an attachment's keys back while a hold lasts, and says whether it did. The input
// lock is held.
func (k *keeper) holdKeys(data []byte) bool {
	a := k.agent
	a.holdMu.Lock()
	hold := a.hold
	if hold != nil && a.heldBytes+len(data) <= heldKeysLimit {
		a.heldKeys = append(a.heldKeys, slices.Clone(data))
		a.heldBytes += len(data)
		a.holdMu.Unlock()
		return true
	}
	a.holdMu.Unlock()
	if hold != nil {
		// The keys would pass the limit: the hold ends, and the keys that it kept come first.
		k.flushHeldKeys(true)
	}
	return false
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
	hold := a.hold
	keys := a.heldKeys
	a.hold, a.heldKeys, a.heldBytes = nil, nil, 0
	a.holdMu.Unlock()
	if hold != nil && hold.timer != nil {
		hold.timer.Stop()
	}
	for _, data := range keys {
		k.writeOwnerKeys(data)
	}
}
