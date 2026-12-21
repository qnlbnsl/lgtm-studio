package projects_test

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestSettledFolderOperationForgetsTypedPath checks issue 1677. A typed path waits in the stored
// command of a folder operation until the machine reports the folder. The report settles the
// operation, and in the same write the command, which still waits for its outcome, loses the typed
// path. The operation's row and the request's receipt never hold it.
func TestSettledFolderOperationForgetsTypedPath(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, reportControls{})
	op := f.admit(t, "typed path", true)
	typed := []byte(op.call.path)
	payload := func() []byte {
		t.Helper()
		return storetest.Scalar[[]byte](t, f.observer, "SELECT payload FROM link_commands WHERE id = $1 AND outcome IS NULL", op.command)
	}
	if !bytes.Contains(payload(), typed) {
		t.Fatal("The open folder command does not carry the typed path that the machine needs.")
	}

	sendFolderReport(t, f.stream, 1, op.facts())
	f.requireAck(t, f.stream, f.machine, 1)
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM folder_operations WHERE id = $1", op.id); state != "succeeded" {
		t.Fatalf("The reported operation is %s, want succeeded.", state)
	}
	stored := payload()
	command := new(linkv1.Command)
	if err := proto.Unmarshal(stored, command); err != nil || command.GetLookAtFolder().GetOperationId() != op.id {
		t.Fatal("The settled operation's command is no longer the folder command.")
	}
	if bytes.Contains(stored, typed) || command.GetLookAtFolder().GetPath() != "" {
		t.Fatal("The command of a settled folder operation still holds the typed path.")
	}
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM folder_operations o WHERE o.id = $1 AND position($2::bytea IN convert_to(o::text, 'UTF8')) > 0)
    OR EXISTS (SELECT FROM receipts r WHERE r.request_key = $3 AND position($2::bytea IN r.request_hash) > 0)`,
		op.id, typed, op.call.key) {
		t.Fatal("The operation's row or the request's receipt holds the typed path.")
	}
}
