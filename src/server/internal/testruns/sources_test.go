package testruns

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestSourceRules proves rules 19 and 20: only a current start of an agent of the machine stores a
// source, a source that does not match its header is refused and leaves no chunk, a stored tree is
// held for the start that sent it, and run_tests refuses a tree that the server does not hold for
// the agent.
func TestSourceRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_sources")
	data := []byte(strings.Repeat("x", 3<<20/2))
	tree := strings.Repeat("c", 40)

	wrong := f.header(tree, data)
	wrong.Sha256[0] ^= 1
	if _, err := f.upload(t, wrong, data); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A source with a wrong digest returned %v, want invalid_argument.", err)
	}
	stale := f.header(tree, data)
	stale.GetAgent().StartId = newID(t)
	if _, err := f.upload(t, stale, data); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("A source of an old start returned %v, want permission_denied.", err)
	}
	var chunks int
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM test_source_chunks`).Scan(&chunks)
	}); err != nil || chunks != 0 {
		t.Fatalf("A refused upload left %d chunks (%v).", chunks, err)
	}

	if _, err := f.runTests(t, &linkv1.TestSource{TreeId: tree}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("run_tests of a tree the server does not hold returned %v, want invalid_argument.", err)
	}
	if stored, err := f.upload(t, f.header(tree, data), data); err != nil || !stored {
		t.Fatalf("Storing the source returned %v, %v.", stored, err)
	}
	var held bool
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		held, err = f.part.HasTestSource(ctx, tx, f.agentMachine, f.header(tree, data))
		return err
	})
	if !held {
		t.Fatal("The server does not hold the stored tree.")
	}
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM test_source_chunks`).Scan(&chunks)
	}); err != nil || chunks != 2 {
		t.Fatalf("A source of 1.5 MiB is %d chunks (%v), want 2.", chunks, err)
	}
}
