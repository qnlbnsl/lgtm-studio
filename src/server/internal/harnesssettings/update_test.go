package harnesssettings

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestHarnessUpdateAttempts(t *testing.T) {
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			var db *store.Store
			path := filepath.Join(t.TempDir(), "update.sqlite")
			reopen := func() {
				t.Helper()
				if db != nil {
					db.Close()
				}
				var err error
				db, err = store.OpenSQLite(t.Context(), path)
				if err != nil {
					t.Fatal(err)
				}
			}
			if engine == "SQLite" {
				migrated.SQLiteFile(t, path, link.Migrations())
				reopen()
				t.Cleanup(func() { db.Close() })
			} else {
				db = migrated.NewStore(t, "harness_update", link.Migrations())
			}
			ctx := t.Context()
			write := func(do func(context.Context, *store.Tx) error) {
				t.Helper()
				if err := db.Write(ctx, do); err != nil {
					t.Fatal(err)
				}
			}
			// Beta has a Codex of its own on the search path, which says nothing about Studio's bundle.
			own, _ := proto.Marshal(&linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "codex", Version: proto.String("9"), Path: proto.String("/bin/codex")}}})
			inventory, _ := proto.Marshal(&linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "codex", Version: proto.String("1")}}})
			write(func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `CREATE TABLE machines(id text PRIMARY KEY,name text,approval text,runs_agents boolean,harnesses bytea)`); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO machines VALUES ('a','Zulu','approved',true,$1),('b','Beta','approved',true,$2),('c','Away','approved',true,$1),('d','Missing','approved',true,NULL),('e','Tests','approved',false,$1),('f','New','waiting',true,$1)`, inventory, own)
				return err
			})
			queued := map[string]string{}
			offline := map[string]bool{"c": true}
			refused := true
			opts := Options{Store: db, CheckInstall: func(_ context.Context, _ *store.Tx, m, h string, update bool) error {
				if offline[m] {
					return connect.NewError(connect.CodeFailedPrecondition, errors.New("offline"))
				}
				return nil
			}, Install: func(ctx context.Context, tx *store.Tx, m, h, url string) (string, error) {
				if m == "b" && refused {
					return "", errInstallRefused
				}
				id, err := store.NewID()
				if err != nil {
					return "", err
				}
				queued[m] = id
				_, err = tx.Exec(ctx, `INSERT INTO link_commands(id,machine_id,action,payload,created_at,expires_at,dispatched,sent_stream_id)
 VALUES ($1,$2,'describe_harness',$3,clock_timestamp(),clock_timestamp()+interval '5 minutes',true,'stream')`, id, m, []byte{})
				return id, err
			}}
			service := New(opts)
			begin := func(h, key string) (string, error) {
				req := connect.NewRequest(&webv1.UpdateHarnessRequest{Harness: h})
				if key != "" {
					req.Header().Set(store.RequestKeyHeader, key)
				}
				res, err := service.UpdateHarness(ctx, req)
				if err != nil {
					return "", err
				}
				return res.Msg.UpdateId, nil
			}
			if _, err := begin("codex", ""); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatal(err)
			}
			if _, err := begin("opencode", "local"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatal(err)
			}
			if _, err := begin("cursor", "absent"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatal(err)
			}
			id, err := begin("codex", "first")
			if err != nil {
				t.Fatal(err)
			}
			first := queued["a"]
			if again, err := begin("codex", "second"); err != nil || again != id || first != queued["a"] {
				t.Fatalf("duplicate update %v %v", again, err)
			}
			snapshot := func() []*webv1.HarnessMachineUpdate {
				t.Helper()
				var res *webv1.FollowHarnessUpdateResponse
				if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					var err error
					res, err = readUpdate(ctx, tx, id)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if res.ServerTime == nil || len(res.Machines) != 2 || res.Machines[0].RunnerId != "b" || res.Machines[1].RunnerId != "a" {
					t.Fatalf("snapshot %v", res)
				}
				return res.Machines
			}
			if m := snapshot()[0]; m.State != 3 || m.Step != 1 || m.EndedAt == nil || m.FromVersion != "" {
				t.Fatal(m)
			}
			retry := func(m, key string) error {
				req := connect.NewRequest(&webv1.RetryHarnessUpdateRequest{RunnerId: m, UpdateId: id})
				req.Header().Set(store.RequestKeyHeader, key)
				_, err := service.RetryHarnessUpdate(ctx, req)
				return err
			}
			if err := retry("a", "busy"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatal(err)
			}
			offline["b"] = true
			if err := retry("b", "away"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatal(err)
			}
			offline["b"], refused = false, false
			if err := retry("b", ""); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatal(err)
			}
			if err := retry("b", "retry"); err != nil {
				t.Fatal(err)
			}
			if command := queued["b"]; retry("b", "retry") != nil || queued["b"] != command {
				t.Fatal("The same retry did not return its receipt.")
			}
			if m := snapshot()[0]; m.State != 1 || m.EndedAt != nil || m.DownloadedAt != nil {
				t.Fatal(m)
			}
			progress := func(command string, percent *uint32, end bool) {
				var downloaded *timestamppb.Timestamp
				if end {
					downloaded = timestamppb.Now()
				}
				write(func(ctx context.Context, tx *store.Tx) error {
					return ApplyInstallOutput(ctx, tx, "a", &linkv1.Event{Report: &linkv1.Event_HarnessInstallOutput{HarnessInstallOutput: &linkv1.HarnessInstallOutput{Harness: "codex", CommandId: command, Version: "2", DownloadPercent: percent, Downloaded: downloaded}}})
				})
			}
			settle := func(m string) {
				write(func(ctx context.Context, tx *store.Tx) error {
					return SettleInstall(ctx, tx, link.Settlement{MachineID: m, Outcome: link.OutcomeFailed, Command: &linkv1.Command{Id: queued[m], Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{Harness: "codex", Install: true}}}})
				})
			}
			progress(first, proto.Uint32(45), false)
			if m := snapshot()[1]; m.GetDownloadPercent() != 45 || m.FromVersion != "1" || m.ToVersion != "2" || m.Step != 1 {
				t.Fatal(m)
			}
			if engine == "SQLite" {
				reopen()
				opts.Store = db
			}
			service = New(opts)
			progress(first, nil, true)
			if m := snapshot()[1]; m.Step != 2 || m.DownloadedAt == nil || m.GetDownloadPercent() != 100 || m.ModelsCheckedAt != nil {
				t.Fatal(m)
			}
			settle("b")
			settle("a")
			for i, m := range snapshot() {
				if m.State != 3 || int(m.Step) != i+1 || m.EndedAt == nil {
					t.Fatal(m)
				}
			}
			if err := retry("a", "again"); err != nil {
				t.Fatal(err)
			}
			progress(first, nil, true)
			if m := snapshot()[1]; m.State != 1 || m.Step != 1 || m.DownloadedAt != nil || m.DownloadPercent != nil || m.ToVersion != "" {
				t.Fatal(m)
			}
		})
	}
}
