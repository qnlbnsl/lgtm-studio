package harnesssettings

import (
	"bytes"
	"context"
	"io/fs"
	"testing"
	"testing/fstest"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestCursorInstallMigrationPreservesExistingInstalls(t *testing.T) {
	t.Parallel()
	current := link.Migrations()
	files := fstest.MapFS{}
	names, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name.Name() >= "0020" {
			continue
		}
		data, err := fs.ReadFile(current.Files, name.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[name.Name()] = &fstest.MapFile{Data: data}
	}
	db := migrated.NewStore(t, "cursor_install_upgrade", store.Migrations{Part: current.Part, Files: files})
	insert := func(harness string) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, 'fixture-machine', 'describe_harness', ''::bytea, clock_timestamp(), clock_timestamp() + interval '1 minute')`, harness); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO harness_installs (id, machine_id, harness, output) VALUES ($1, 'fixture-machine', $1, 'retained output'::bytea)", harness)
			return err
		})
	}
	if err := insert("codex"); err != nil {
		t.Fatal(err)
	}
	if err := insert("cursor"); err == nil {
		t.Fatal("The old schema unexpectedly accepted Cursor.")
	}
	if err := db.Migrate(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	for _, harness := range []string{"claude", "antigravity", "cursor", "opencode"} {
		if err := insert(harness); err != nil {
			t.Fatalf("The upgraded schema refused %s: %v.", harness, err)
		}
	}
	if err := insert("unknown"); err == nil {
		t.Fatal("The upgraded schema accepted an unsupported harness.")
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var output []byte
		if err := tx.QueryRow(ctx, "SELECT output FROM harness_installs WHERE id = 'codex'").Scan(&output); err != nil {
			return err
		}
		if string(output) != "retained output" {
			t.Fatal("The upgrade changed the existing install's output.")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestInstallReceiptOutputAndSettlement(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "harness_install_watch", link.Migrations())
	ctx := t.Context()
	const machine = "fixture-machine"
	const id = "b902011c-9f05-4163-bec7-587077064af3"
	const running = webv1.HarnessInstallState_HARNESS_INSTALL_STATE_RUNNING
	write := func(run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE machines (id text PRIMARY KEY, harnesses bytea)")
		return err
	})

	queued := 0
	service := New(Options{Store: db, CheckInstall: func(context.Context, *store.Tx, string, string, bool) error { return nil }, Install: func(ctx context.Context, tx *store.Tx, machine, harness, localURL string) (string, error) {
		queued++
		_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at, sent_stream_id, dispatched)
VALUES ($1, $2, 'describe_harness', ''::bytea, clock_timestamp(), clock_timestamp() + interval '1 minute', 'fixture-stream', true)`, id, machine)
		return id, err
	}})
	install := func() {
		t.Helper()
		req := connect.NewRequest(&webv1.InstallHarnessRequest{RunnerId: machine, Harness: "codex"})
		req.Header().Set(store.RequestKeyHeader, "install-codex")
		reply, err := service.InstallHarness(ctx, req)
		if err != nil || reply.Msg.GetInstallId() != id {
			t.Fatalf("InstallHarness did not return the command identifier: %v, %v.", reply, err)
		}
	}
	install()
	install()
	update := connect.NewRequest(&webv1.InstallHarnessRequest{RunnerId: machine, Harness: "codex", Update: true})
	update.Header().Set(store.RequestKeyHeader, "install-codex")
	if _, err := service.InstallHarness(ctx, update); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("An update must not replay an earlier installation receipt: %v", err)
	}
	update.Header().Set(store.RequestKeyHeader, "update-codex")
	if _, err := service.InstallHarness(ctx, update); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("InstallHarness accepted a single-machine Codex update. %v", err)
	}
	if queued != 1 {
		t.Fatalf("The same request key queued %d installations.", queued)
	}

	report := func(client, harness string, data []byte) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error {
			return ApplyInstallOutput(ctx, tx, client, &linkv1.Event{Report: &linkv1.Event_HarnessInstallOutput{
				HarnessInstallOutput: &linkv1.HarnessInstallOutput{Harness: harness, Output: data},
			}})
		})
	}
	expect := func(state webv1.HarnessInstallState, output []byte) {
		t.Helper()
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			frame, err := readInstall(ctx, tx, id)
			if err != nil {
				return err
			}
			if frame.GetState() != state || !bytes.Equal(frame.GetOutput(), output) {
				t.Errorf("The install has state %v and %d output bytes, want %v and %d bytes.", frame.GetState(), len(frame.GetOutput()), state, len(output))
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	report("another-machine", "codex", []byte("ignored"))
	report(machine, "claude", []byte("ignored"))
	expect(running, nil)
	first := bytes.Repeat([]byte("a"), installOutputLimit-1)
	report(machine, "codex", first)
	report(machine, "codex", []byte("bc"))
	atLimit := append(first, 'b')
	report(machine, "codex", []byte("ignored"))
	expect(running, atLimit)

	command := &linkv1.Command{Id: id, Action: &linkv1.Command_DescribeHarness{
		DescribeHarness: &linkv1.DescribeHarness{Harness: "codex", Install: true},
	}}
	inventory, err := proto.Marshal(&linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
		{Name: "codex", Version: proto.String("0.172.0")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO machines (id, harnesses) VALUES ($1, $2)", machine, inventory); err != nil {
			return err
		}
		return SettleInstall(ctx, tx, link.Settlement{MachineID: machine, Command: command, Outcome: link.OutcomeDone})
	})
	expect(webv1.HarnessInstallState_HARNESS_INSTALL_STATE_INSTALLED, atLimit)
}
