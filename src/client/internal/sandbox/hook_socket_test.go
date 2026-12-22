package sandbox

import (
	"path/filepath"
	"testing"
)

// TestPlanShowsTheHookSocket checks that an interactive start's sandbox shows the keeper's socket of
// hooks, writable, so that the program's hooks reach the keeper from inside it (item X2 of
// docs/specs/2026-12-04-interactive-parity-design.md, rule 25).
func TestPlanShowsTheHookSocket(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	l.spec.HookSocket = filepath.Join(l.root, "run", "h.sock")
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	row, ok := rowAt(plan, l.spec.HookSocket)
	if !ok || row.Kind != RowBind || row.Source != l.spec.HookSocket || !row.Writable {
		t.Fatalf("the hook socket's row is %+v (%v), want a writable bind of itself", row, ok)
	}
}
