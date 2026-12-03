package selection

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestIsolationAllows checks rule 28 of part 12: Codex runs below "Full access" only where its own
// sandbox nests, Claude Code and "Full access" are never held back, and a machine that reported no
// probe is left to the client's refusal.
func TestIsolationAllows(t *testing.T) {
	notNested := &linkv1.Isolation{State: linkv1.IsolationState_ISOLATION_STATE_WORKS}
	nested := &linkv1.Isolation{State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}}
	cases := []struct {
		name       string
		harness    string
		fullAccess bool
		isolation  *linkv1.Isolation
		want       bool
	}{
		{"CodexNotNested", "codex", false, notNested, false},
		{"CodexNotNestedFullAccess", "codex", true, notNested, true},
		{"CodexNested", "codex", false, nested, true},
		{"ClaudeNotNested", "claude", false, notNested, true},
		{"NoProbe", "codex", false, nil, true},
	}
	for _, tc := range cases {
		if got := IsolationAllows(tc.harness, tc.fullAccess, tc.isolation); got != tc.want {
			t.Errorf("%s: IsolationAllows is %v, want %v.", tc.name, got, tc.want)
		}
	}
}
