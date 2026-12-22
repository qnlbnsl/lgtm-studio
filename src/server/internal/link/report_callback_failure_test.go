package link

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// A domain error passes through the store unchanged, so the test can tell it from any other failure.
var errFixtureReportCallback = store.NewDomainError("The fixture report callback failed on purpose.")

// TestReportCallbackFailureRollsBack holds issue 1690. A report function of a part runs inside the
// link's write. When it fails, the link returns its error and the whole write rolls back: the event
// mark, the part's own write, the machine's record, the connection flags and the feed stay as they
// were. The same event then applies once the callback succeeds. A report observer fails the same way.
func TestReportCallbackFailureRollsBack(t *testing.T) {
	t.Parallel()
	harnessVersion := "1.0.0"
	for _, tc := range []struct {
		name     string
		kind     ReportKind
		observer bool
		event    func(t *testing.T) *linkv1.Event
	}{
		{
			name: "OwnerRoute", kind: ReportFolderSeen,
			event: func(t *testing.T) *linkv1.Event {
				return folderFactsEvent(1, fixtureStreamID(t), fixtureStreamID(t))
			},
		},
		{
			// The harness route writes the machine's harnesses before it calls the part.
			name: "HarnessRoute", kind: ReportHarnessesFound,
			event: func(*testing.T) *linkv1.Event {
				return &linkv1.Event{Number: 1, Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{
					Harnesses: []*linkv1.Harness{{Name: "claude", Version: &harnessVersion}},
				}}}
			},
		},
		{
			name: "Observer", kind: ReportFolderSeen, observer: true,
			event: func(t *testing.T) *linkv1.Event {
				return folderFactsEvent(1, fixtureStreamID(t), fixtureStreamID(t))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPresenceFixture(t, nil)
			m := f.machine(t, bytes.Repeat([]byte{7}, 32), "failing report callback")
			f.approve(t, m.ID)
			stream := f.admit(t, m.ID, 1)
			storetest.Exec(t, f.obs, "CREATE TABLE fixture_report_writes (hook text NOT NULL, number bigint NOT NULL)")

			var fail atomic.Bool
			var ownerCalls atomic.Int32
			// Each callback writes a part record before it decides, so a kept error shows as a kept row.
			callback := func(name string, failing bool) func(context.Context, *store.Tx, string, *linkv1.Event) error {
				return func(ctx context.Context, tx *store.Tx, _ string, event *linkv1.Event) error {
					if name == "owner" {
						ownerCalls.Add(1)
					}
					if _, err := tx.Exec(ctx, "INSERT INTO fixture_report_writes (hook, number) VALUES ($1, $2)",
						name, int64(event.GetNumber())); err != nil {
						return err
					}
					if failing && fail.Load() {
						return errFixtureReportCallback
					}
					return nil
				}
			}
			hooks := PartHooks{ReportApplied: map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
				tc.kind: callback("owner", !tc.observer),
			}}
			if tc.observer {
				hooks.ReportObserved = map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
					tc.kind: callback("observer", true),
				}
			}
			if err := f.state.RegisterPart(hooks); err != nil {
				t.Fatal("The fixture part could not register its report routes.")
			}
			outboxFixtureExec(t, f.obs, `UPDATE link_connections SET last_heard_at = clock_timestamp() - interval '1 hour'
				WHERE machine_id = $1`, m.ID)
			heard := storetest.Scalar[string](t, f.obs, "SELECT last_heard_at::text FROM link_connections WHERE machine_id = $1", m.ID)
			head := f.head(t)
			event := tc.event(t)

			fail.Store(true)
			result, err := f.state.ApplyEvent(t.Context(), m.ID, stream.ID, event)
			if !errors.Is(err, errFixtureReportCallback) || result != (EventResult{}) {
				t.Fatal("The link did not return the error of the failing report callback.")
			}
			if tc.observer && ownerCalls.Load() != 0 {
				t.Error("The owner's route ran after its observer failed.")
			}
			if got := eventMark(t, f, m.ID); got != 0 {
				t.Errorf("The failed write committed the event mark %d.", got)
			}
			if storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_report_writes") != 0 {
				t.Error("A part's write inside the failed report survived the rollback.")
			}
			if storetest.Scalar[bool](t, f.obs, "SELECT harnesses_scanned FROM machines WHERE id = $1", m.ID) ||
				storetest.Scalar[bool](t, f.obs, "SELECT harnesses_received FROM link_connections WHERE machine_id = $1", m.ID) {
				t.Error("The machine's harnesses survived the rollback of the failed report.")
			}
			if storetest.Scalar[string](t, f.obs, "SELECT last_heard_at::text FROM link_connections WHERE machine_id = $1", m.ID) != heard {
				t.Error("The failed report refreshed the time the machine was last heard.")
			}
			if f.head(t) != head {
				t.Error("The failed report published a feed reference.")
			}

			fail.Store(false)
			result, err = f.state.ApplyEvent(t.Context(), m.ID, stream.ID, event)
			if err != nil || result != (EventResult{Mark: 1, Applied: true}) {
				t.Fatal("The same event did not apply once its report callback succeeded.")
			}
			wantRows := int64(1)
			if tc.observer {
				wantRows = 2
			}
			if eventMark(t, f, m.ID) != 1 ||
				storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM fixture_report_writes WHERE number = 1") != wantRows {
				t.Error("The retried report did not commit its mark and each callback's write once.")
			}
			if tc.kind == ReportHarnessesFound &&
				!storetest.Scalar[bool](t, f.obs, "SELECT harnesses_scanned FROM machines WHERE id = $1", m.ID) {
				t.Error("The retried harness report did not store the machine's harnesses.")
			}
		})
	}
}
