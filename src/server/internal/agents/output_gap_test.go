package agents

import (
	"math"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestToolOutputOneGapNotePerCall checks that a lost piece of a tool's whole output adds one
// note that output is missing, however many later pieces of the same call arrive.
func TestToolOutputOneGapNotePerCall(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	piece := strings.Repeat("x", 10)
	for _, itemID := range []string{recordsID(t), recordsID(t)} {
		f.apply(t, f.machine, toolOutput(itemID, "Run a command", 1, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS))
		f.apply(t, f.machine, toolOutputChunk(itemID, 0, piece))
		// The piece at position 10 is lost, and ten later pieces follow it.
		for position := 20; position <= 110; position += 10 {
			f.apply(t, f.machine, toolOutputChunk(itemID, uint32(position), piece))
		}
	}

	notes := 0
	for _, item := range readSavedThreadPage(t, f, math.MaxInt64).GetItems() {
		if item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING {
			notes++
		}
	}
	if notes != 2 {
		t.Errorf("Two tool calls that each lost a piece left %d notes that output is missing, want one for each call.", notes)
	}
}
