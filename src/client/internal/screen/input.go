package screen

import "time"

// EditorInput records when owner input and the viewport last changed the editor's certainty.
// The terminal keeper reads and writes it together with the viewport. Revision advances with
// every owner key and with every prompt or erasure that the keeper writes into the editor.
// ReadSince is the time at which the rules first read the current state, input and overlay of the
// viewport; the zero time says that the viewport was reset and nothing was read since.
type EditorInput struct {
	EmptySince    time.Time
	ReadSince     time.Time
	Revision      uint64
	Escape        uint64
	PossibleSpace bool
	HiddenSpace   bool
}

func (s *Screen) EditorInput() *EditorInput { return &s.input }

// Settle is how long a reading of the viewport must stay the same before it counts: a state, an
// empty editor or the return of the editor counts only on two readings at least this far apart.
// The pinned program draws an idle and empty editor for 10 to 40 milliseconds when a permission
// dialog closes inside a turn.
const Settle = 100 * time.Millisecond

// Settled says whether the current reading was first read at least Settle ago.
func (e *EditorInput) Settled(now time.Time) bool {
	return !e.ReadSince.IsZero() && now.Sub(e.ReadSince) >= Settle
}
