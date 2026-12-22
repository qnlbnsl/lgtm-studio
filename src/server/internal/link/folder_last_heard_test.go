package link

import (
	"bytes"
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestFolderReportRefreshesLastHeard holds point 4 of issue 1702. An applied folder report refreshes
// the time the machine was last heard, as Facts and harness reports do.
func TestFolderReportRefreshesLastHeard(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, bytes.Repeat([]byte{1}, 32), "folder report heard")
	f.approve(t, m.ID)
	stream := f.admit(t, m.ID, 1)
	var calls int
	if err := f.state.RegisterPart(PartHooks{ReportApplied: map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
		ReportFolderSeen: func(context.Context, *store.Tx, string, *linkv1.Event) error {
			calls++
			return nil
		},
	}}); err != nil {
		t.Fatal("The folder part could not register its route.")
	}
	outboxFixtureExec(t, f.obs, `UPDATE link_connections SET last_heard_at = clock_timestamp() - interval '1 hour'
		WHERE machine_id = $1`, m.ID)
	before := storetest.Scalar[time.Time](t, f.obs, "SELECT clock_timestamp()")

	result, err := f.state.ApplyEvent(t.Context(), m.ID, stream.ID, folderFactsEvent(1, fixtureStreamID(t), fixtureStreamID(t)))
	if err != nil || !result.Applied || calls != 1 {
		t.Fatal("The folder report did not reach its route as an applied event.")
	}
	heard := storetest.Scalar[time.Time](t, f.obs, "SELECT last_heard_at FROM link_connections WHERE machine_id = $1", m.ID)
	if heard.Before(before) {
		t.Error("The applied folder report did not refresh the time the machine was last heard.")
	}
}
