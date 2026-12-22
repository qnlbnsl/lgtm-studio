package selection

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A Seatbelt probe must explicitly support external isolation to replace Codex's nested sandbox.
func TestIsolationAllows(t *testing.T) {
	t.Parallel()
	notNested := &linkv1.Isolation{State: linkv1.IsolationState_ISOLATION_STATE_WORKS}
	nested := &linkv1.Isolation{State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}}
	external := func(kind linkv1.IsolationKind, state linkv1.IsolationState) *linkv1.Isolation {
		return &linkv1.Isolation{Kind: kind, State: state, CodexExternalSandbox: true}
	}
	const seatbelt = linkv1.IsolationKind_ISOLATION_KIND_SEATBELT
	const works = linkv1.IsolationState_ISOLATION_STATE_WORKS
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
		{"OlderSeatbelt", "codex", false, &linkv1.Isolation{Kind: seatbelt, State: works}, false},
		{"ExternalSeatbelt", "codex", false, external(seatbelt, works), true},
		{"RefusedSeatbelt", "codex", false, external(seatbelt, linkv1.IsolationState_ISOLATION_STATE_REFUSED), false},
		{"MissingSeatbelt", "codex", false, external(seatbelt, linkv1.IsolationState_ISOLATION_STATE_MISSING), false},
		{"ExternalBubblewrap", "codex", false, external(linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, works), false},
		{"ClaudeNotNested", "claude", false, notNested, true},
		{"NoProbe", "codex", false, nil, true},
	}
	for _, tc := range cases {
		if got := IsolationAllows(tc.harness, tc.fullAccess, tc.isolation); got != tc.want {
			t.Errorf("%s: IsolationAllows is %v, want %v.", tc.name, got, tc.want)
		}
	}
}
