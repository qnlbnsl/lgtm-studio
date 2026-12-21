package link

import (
	"bytes"
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestPrivateNetworkStoredFromFacts checks rules 56 and 57 of part 12 on the server: the private
// network of a probe is stored with the probe, the Machines page shows it, and the next probe
// replaces it, so that a machine whose pasta is gone shows "Missing".
func TestPrivateNetworkStoredFromFacts(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, bytes.Repeat([]byte{9}, 32), "private network facts")
	s := f.admit(t, m.ID, 1)
	f.approve(t, m.ID)
	shown := func() lgtmv1.ClientIsolationState {
		t.Helper()
		var machine machines.Machine
		if err := f.s.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			machine, err = f.r.Get(ctx, tx, m.ID)
			return err
		}); err != nil {
			t.Fatal("The machine could not be read.")
		}
		return machines.Project(machine).GetIsolation().GetPrivateNetwork()
	}
	report := func(number uint64, network linkv1.IsolationState) {
		t.Helper()
		isolation := workingIsolation()
		isolation.PrivateNetwork = network
		requireEvent(t, f, m.ID, s.ID, &linkv1.Event{Number: number,
			Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Linux", Cores: 2, Isolation: isolation}}}, number, true)
	}

	report(1, linkv1.IsolationState_ISOLATION_STATE_WORKS)
	if got := shown(); got != lgtmv1.ClientIsolationState_CLIENT_ISOLATION_STATE_WORKS {
		t.Errorf("A working private network must show Works, got %v.", got)
	}
	report(2, linkv1.IsolationState_ISOLATION_STATE_MISSING)
	if got := shown(); got != lgtmv1.ClientIsolationState_CLIENT_ISOLATION_STATE_MISSING {
		t.Errorf("A probe without pasta must show the private network Missing, got %v.", got)
	}
	report(3, linkv1.IsolationState_ISOLATION_STATE_REFUSED)
	if got := shown(); got != lgtmv1.ClientIsolationState_CLIENT_ISOLATION_STATE_REFUSED {
		t.Errorf("A failed network check must show the private network Refused, got %v.", got)
	}
	report(4, linkv1.IsolationState_ISOLATION_STATE_UNSPECIFIED)
	if got := shown(); got != lgtmv1.ClientIsolationState_CLIENT_ISOLATION_STATE_UNSPECIFIED {
		t.Errorf("A probe without a private network must show none, got %v.", got)
	}
}
