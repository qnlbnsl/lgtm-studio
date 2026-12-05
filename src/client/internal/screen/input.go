package screen

import "time"

// EditorInput records when owner input and the viewport last changed the editor's certainty.
// The terminal keeper reads and writes it together with the viewport. Revision advances with
// every owner key and with every prompt or erasure that the keeper writes into the editor.
type EditorInput struct {
	EmptySince    time.Time
	Revision      uint64
	Escape        uint64
	PossibleSpace bool
	HiddenSpace   bool
}

func (s *Screen) EditorInput() *EditorInput { return &s.input }
