package workflow_test

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// TestAnOldCopyOpensAfterTheUpgrade upgrades a database of version 3 whose sprint keeps a copy from
// before agents and steps were in the format. The copy still opens, with its phases.
func TestAnOldCopyOpensAfterTheUpgrade(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "workflow_old_copy"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	workflowtest.Exec(t, db, `
CREATE TABLE sprints (id text PRIMARY KEY, workflow_sha256 bytea NOT NULL);
CREATE TABLE project_stages (project_id text PRIMARY KEY, workflow_sha256 bytea NOT NULL)`)
	current := workflow.Migrations()
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Compare(entry.Name(), "0004_") >= 0 {
			break
		}
		data, err := fs.ReadFile(current.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = &fstest.MapFile{Data: data}
	}
	if err := db.Migrate(t.Context(), store.Migrations{Part: current.Part, Files: before}); err != nil {
		t.Fatalf("The schema could not migrate to version 3: %v", err)
	}
	old, err := os.ReadFile("testdata/build-loop-04a905fa.json")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(old)
	workflowtest.Exec(t, db, "INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2)", sum[:], old)
	workflowtest.Exec(t, db, "INSERT INTO sprints VALUES ('s1', $1)", sum[:])
	if err := db.Migrate(t.Context(), current); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var kept []byte
		if err := tx.QueryRow(ctx, "SELECT workflow_sha256 FROM sprints WHERE id = 's1'").Scan(&kept); err != nil {
			return err
		}
		w, err := workflow.Kept(ctx, tx, kept)
		if err == nil && workflow.Phase(w, "build") == nil {
			t.Error("The old copy opened without its phases.")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
