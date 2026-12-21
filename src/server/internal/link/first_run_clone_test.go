package link

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// TestPendingClone checks that GetPushToken's clone_operation_id names only a dispatched,
// unfinished clone of the machine on its current stream, as the guided first run of 2026-12-07
// needs.
func TestPendingClone(t *testing.T) {
	t.Parallel()
	s := migrated.NewStore(t, "pending_clone", machines.Migrations(), Migrations())
	ctx := t.Context()
	payload, err := proto.Marshal(&linkv1.Command{Action: &linkv1.Command_CloneRepository{CloneRepository: &linkv1.CloneRepository{
		OperationId: firstRunOperation, CloneLink: "https://github.com/octo/alpha.git", Name: "alpha"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO link_machines (machine_id) VALUES ('machine'), ('other');
INSERT INTO link_connections (machine_id, stream_id, generation, connected_at, last_heard_at)
VALUES ('machine', 'stream', 1, now(), now()), ('other', 'other-stream', 1, now(), now())`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at, sent_stream_id, dispatched) VALUES
    ('clone', 'machine', 'clone_repository', $1, now(), now() + interval '1 hour', 'stream', true),
    ('stale', 'machine', 'clone_repository', $1, now(), now() + interval '1 hour', 'old-stream', true)`, payload)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	pending := func(machineID, operationID string) (string, error) {
		var link string
		var refusal error
		if err := s.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			link, refusal = PendingClone(ctx, tx, machineID, operationID)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return link, refusal
	}
	if link, err := pending("machine", firstRunOperation); err != nil || link != "https://github.com/octo/alpha.git" {
		t.Fatalf("The pending clone answered %q and %v.", link, err)
	}
	if _, err := pending("other", firstRunOperation); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Another machine read the clone: %v.", err)
	}
	if _, err := pending("machine", firstRunCommand); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Another operation read the clone: %v.", err)
	}
	if err := s.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE link_commands SET outcome = 'done', finished_at = now(), payload = NULL WHERE id = 'clone'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := pending("machine", firstRunOperation); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("A finished clone still answered: %v.", err)
	}
}
