package terminals

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

// The pump shares the machine's output across pages. A new agent page asks it to start a new
// attachment so the keeper draws a current viewport, even while existing pages stay connected.
type agentViewport struct {
	requested, opened, from, end uint64
}

func (t *live) requestViewport(page *attachment) {
	t.viewport.requested++
	page.viewport = t.viewport.requested
	if t.call != nil {
		t.call.Close()
	}
}

func (t *live) acceptViewportCall(call *machinecalls.Long, offset, request uint64, offsets *linkv1.TerminalOpened) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended || request != t.viewport.requested {
		return false
	}
	if t.agentID != nil {
		t.viewport.opened = request
		t.viewport.from, t.viewport.end = offsets.GetOldestOffset(), offsets.GetNextOffset()
		// A displayed cell can carry a base character and several combining characters.
		const maxDrawBytes = 6 << 20
		if t.viewport.end < t.viewport.from || t.viewport.end-t.viewport.from > maxDrawBytes {
			t.viewport.end = t.viewport.from
		}
	}
	t.call = call
	t.syncLocked(offset, offsets)
	return true
}
