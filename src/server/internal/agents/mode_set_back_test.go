package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestModeSetBackNote checks that the runner's note "mode set back" is kept in the thread as its
// note, stage 1, part 2, and that a note of an unknown kind is still dropped.
func TestModeSetBackNote(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	subject := "bypassPermissions"
	note := func(kind linkv1.OutputNoteKind) *linkv1.ThreadOutput {
		return &linkv1.ThreadOutput{
			ItemId: recordsID(t), Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
			Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: kind, Subject: &subject}},
		}
	}
	f.apply(t, f.machine, note(linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_MODE_SET_BACK))
	f.requireNote(t, 2, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_MODE_SET_BACK, &subject)
	before := f.state(t)
	// Kinds 3 and 4 are the notes of a compaction (stage 2, part 8), so 5 is the first unknown kind.
	f.apply(t, f.machine, note(linkv1.OutputNoteKind(5)))
	f.requireUnchanged(t, before)
}
