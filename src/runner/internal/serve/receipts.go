package serve

import (
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// receiptLife is how long the runner keeps the reply of a changing call.
const receiptLife = 10 * time.Minute

// receipts keeps the reply of each changing call for 10 minutes, so that a call that the server
// sends again with the same identifier gets the first reply and runs nothing. Receipts outlive a
// service stream, because a repeated call comes on the next one.
type receipts struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]*receipt
}

// receipt is the reply of one changing call. done closes when frames holds the reply.
type receipt struct {
	done   chan struct{}
	frames []*linkv1.ServeRequest
	// A template creation also returns its manifest under the stream credit window.
	download []byte
	at       time.Time
}

func newReceipts(now func() time.Time) *receipts {
	return &receipts{now: now, entries: make(map[string]*receipt)}
}

// lookup returns the receipt of a call that ran or runs.
func (r *receipts) lookup(id string) (*receipt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	entry, ok := r.entries[id]
	return entry, ok
}

// begin records that a changing call starts to run. It returns false when the call already ran or
// runs, with that receipt.
func (r *receipts) begin(id string) (*receipt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sweepLocked()
	if entry, ok := r.entries[id]; ok {
		return entry, false
	}
	entry := &receipt{done: make(chan struct{}), at: r.now()}
	r.entries[id] = entry
	return entry, true
}

// finish stores the reply of a call and wakes every repeat that waits for it.
func (r *receipts) finish(entry *receipt, frames []*linkv1.ServeRequest) {
	r.mu.Lock()
	entry.frames, entry.at = frames, r.now()
	r.mu.Unlock()
	close(entry.done)
}

// sweepLocked forgets the finished receipts older than their life.
func (r *receipts) sweepLocked() {
	now := r.now()
	for id, entry := range r.entries {
		select {
		case <-entry.done:
			if now.Sub(entry.at) >= receiptLife {
				delete(r.entries, id)
			}
		default:
		}
	}
}
