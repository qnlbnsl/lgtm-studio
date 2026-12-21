package testruns

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSourceUploadAcceptsAnotherPackingOfTheSameTree(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_duplicate_upload")
	tree := strings.Repeat("d", 40)
	first, second := []byte("first packing"), []byte("second packing of the same tree")
	for _, archive := range [][]byte{first, second} {
		// Both uploads can be in flight after seeing a miss, before the first commits.
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			exists, err := f.part.HasTestSource(ctx, tx, f.agentMachine, f.header(tree, archive))
			if exists {
				t.Error("The tree was already held before either upload.")
			}
			return err
		})
	}
	for _, archive := range [][]byte{first, second} {
		if ok, err := f.upload(t, f.header(tree, archive), archive); err != nil || !ok {
			t.Fatalf("Uploading a valid packing of the same tree returned %v, %v.", ok, err)
		}
	}
	var size int64
	var digest []byte
	var chunks int
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `
SELECT size_bytes, sha256, (SELECT count(*) FROM test_source_chunks)
FROM test_sources WHERE tree_id = $1`, tree).Scan(&size, &digest, &chunks)
	}); err != nil {
		t.Fatal(err)
	}
	if size != int64(len(first)) || !bytes.Equal(digest, f.header(tree, first).GetSha256()) || chunks != 1 {
		t.Errorf("The first packing should be the only retained source. Got %d bytes and %d chunks.", size, chunks)
	}
}
