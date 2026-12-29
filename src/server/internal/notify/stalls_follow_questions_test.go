package notify

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// A stall was a question before it was an event of its own, so settings that were saved with questions on
// notify of it, until a person switches it off.
func TestSavedSettingsKeepTheStallNotification(t *testing.T) {
	t.Parallel()
	const question, merge, stalled = lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.NotifyEvent_NOTIFY_EVENT_MERGE, lgtmv1.NotifyEvent_NOTIFY_EVENT_PROJECT_STALLED
	for _, backend := range []string{"PostgreSQL", "SQLite"} {
		for name, c := range map[string]struct {
			saved []lgtmv1.NotifyEvent
			on    bool
		}{"questionsOn": {[]lgtmv1.NotifyEvent{question, merge}, true}, "questionsOff": {[]lgtmv1.NotifyEvent{merge}, false}, "neverSaved": {nil, true}} {
			t.Run(backend+"/"+name, func(t *testing.T) {
				t.Parallel()
				check := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				var db *store.Store
				var err error
				if backend == "SQLite" {
					db, err = store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
				} else {
					db, err = store.Open(t.Context(), storetest.NewDatabase(t, "notify_follow"), store.ConnectionPolicy{})
				}
				check(err)
				t.Cleanup(db.Close)
				before := fstest.MapFS{}
				names, err := fs.Glob(Migrations().Files, "000[1-3]_*.sql")
				check(err)
				for _, name := range names {
					data, err := fs.ReadFile(Migrations().Files, name)
					check(err)
					before[name] = &fstest.MapFile{Data: data}
				}
				check(db.Migrate(t.Context(), store.Migrations{Part: Migrations().Part, Files: before}))
				if c.saved != nil {
					data, err := proto.Marshal(&lgtmv1.NotificationSettings{Events: c.saved})
					check(err)
					check(db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						_, err := tx.Exec(ctx, "UPDATE notification_settings SET revision = 2, settings = $1 WHERE id = 1", data)
						return err
					}))
				}
				check(db.Migrate(t.Context(), Migrations()))
				read := func() (s *lgtmv1.NotificationSettings) {
					t.Helper()
					check(db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) (err error) { s, err = Read(ctx, tx); return err }))
					return s
				}
				settings := read()
				if eventOn(settings, stalled) != c.on {
					t.Fatalf("After the update the events are %v.", settings.Events)
				}
				settings.Events = []lgtmv1.NotifyEvent{question}
				check(db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					current, err := lockSettings(ctx, tx, settings.Revision)
					if err != nil {
						return err
					}
					current.Events = settings.Events
					_, err = saveSettings(ctx, tx, current)
					return err
				}))
				if s := read(); eventOn(s, stalled) {
					t.Fatalf("A person switched the event off, and the events are %v.", s.Events)
				}
			})
		}
	}
}
