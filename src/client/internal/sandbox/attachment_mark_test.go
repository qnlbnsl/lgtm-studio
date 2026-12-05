package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
)

// TestPlanHidesTheAttachmentMark checks that an agent can neither read nor change the attachment
// mark in the Git folder of its checkout (issue 1718): the plan mounts the empty entry of mode 0000
// over it, read-only, and names it hidden, so that Seatbelt denies it too.
func TestPlanHidesTheAttachmentMark(t *testing.T) {
	l := newLayout(t)
	mark := filepath.Join(l.gitFolder, folders.AttachmentMarkName)
	writeFile(t, mark, "0123456789abcdef0123456789abcdef\n")
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	row, ok := rowAt(plan, mark)
	if !ok || row.Kind != RowBind || row.Source != HiddenEntry(l.spec.StateFolder) || row.Writable {
		t.Fatalf("the mark's row is %+v (%v), want a read-only bind of the hidden entry", row, ok)
	}
	if info, err := os.Stat(row.Source); err != nil || info.Mode().Perm() != 0 || info.Size() != 0 {
		t.Fatalf("the hidden entry is %v (%v), want an empty file of mode 0000", info, err)
	}
	hidden := false
	for _, path := range plan.Hidden {
		hidden = hidden || path == mark
	}
	if !hidden {
		t.Fatalf("the plan hides %v, want the mark among them", plan.Hidden)
	}
}
