package runner

import (
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

// TestDialogScreeningFindsABrokenSecret checks the screening of a dialog's text in the keeper
// (issue 1931, review round 1): a secret that the program wrapped over two rows, inside the
// borders of its box, withholds the dialog, and a secret across the report's size leaves none of
// its bytes in the cut text.
func TestDialogScreeningFindsABrokenSecret(t *testing.T) {
	t.Parallel()
	const secret = "sk-fixture-0123456789abcdefghij"
	filter := &keeperFilter{}
	filter.add([][]byte{[]byte(secret)})
	display := filter.outputFilter().Display

	if got := screenDialog(display, "Do you trust the files in this folder?\n❯ 1. Yes\n  2. No"); got != "Do you trust the files in this folder?\n❯ 1. Yes\n  2. No" {
		t.Fatalf("A dialog without a secret was screened to %q.", got)
	}
	if got := screenDialog(display, "Use the key "+secret+"?"); strings.Contains(got, secret) || got == keeperRedacted {
		t.Fatalf("A whole secret on one row gave %q, want it masked in place.", got)
	}
	wrapped := "│ Use the key " + secret[:12] + " │\n│ " + secret[12:] + " now? │"
	if got := screenDialog(display, wrapped); got != keeperRedacted {
		t.Fatalf("A secret wrapped over two rows gave %q, want the dialog withheld.", got)
	}

	long := strings.Repeat("x", screen.DialogLimit-10) + secret + " end"
	got := screenDialog(display, long)
	if len(got) > screen.DialogLimit || strings.Contains(got, secret[:8]) {
		t.Fatalf("A secret across the cut left %q at the end of the cut text.", got[max(0, len(got)-20):])
	}
}
