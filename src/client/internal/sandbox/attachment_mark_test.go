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

// TestPlanHidesTheMarksOfLinkedWorktrees checks that an agent in a linked worktree can neither read
// nor change the mark in its own private Git folder, nor the mark of another attached worktree of
// the same repository, which lie under the worktrees folder of the common Git folder (issue 1718).
func TestPlanHidesTheMarksOfLinkedWorktrees(t *testing.T) {
	l := newLayout(t)
	own := filepath.Join(l.gitFolder, "worktrees", "agent-1", folders.AttachmentMarkName)
	other := filepath.Join(l.gitFolder, "worktrees", "other", folders.AttachmentMarkName)
	writeFile(t, own, "0123456789abcdef0123456789abcdef\n")
	writeFile(t, other, "fedcba9876543210fedcba9876543210\n")
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	for _, mark := range []string{own, other} {
		row, ok := rowAt(plan, mark)
		if !ok || row.Kind != RowBind || row.Source != HiddenEntry(l.spec.StateFolder) || row.Writable {
			t.Errorf("the row of %s is %+v (%v), want a read-only bind of the hidden entry", mark, row, ok)
		}
		hidden := false
		for _, path := range plan.Hidden {
			hidden = hidden || path == mark
		}
		if !hidden {
			t.Errorf("the plan hides %v, want %s among them", plan.Hidden, mark)
		}
	}
}
