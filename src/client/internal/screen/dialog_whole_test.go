package screen

import (
	"strings"
	"testing"
)

// TestDialogTextIsWhole checks that the screen gives the whole text of a dialog and leaves the cut
// to the keeper, which screens the text for secrets first (issue 1931, review round 1).
func TestDialogTextIsWhole(t *testing.T) {
	t.Parallel()
	row := strings.Repeat("a", 100)
	var lines []string
	for range 30 {
		lines = append(lines, row)
	}
	lines = append(lines, "  the last row ")
	got := rule{state: Waiting}.dialog(lines)
	if want := strings.Repeat(row+"\n", 30) + "the last row"; got != want {
		t.Fatalf("The dialog's text has %d bytes, want the whole %d.", len(got), len(want))
	}
}
