package workflow_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// TestMigrationDropsTheLeadCapFromStoredBodies upgrades a Workflow database at version 3 that holds
// a sprint's and a project's kept copy of the shipped workflow with "lead_cap_points": 0, a
// repository's override with leadCapPoints, and a copy that is not JSON. Migration 4 removes the key
// from every body (the owner's decision of 2026-12-06, issue 1635): the sprint and the project keep
// the rewritten copy under its new SHA-256 and workflow.Kept loads it, the override parses, and the
// copy that is not JSON stays as it was.
func TestMigrationDropsTheLeadCapFromStoredBodies(t *testing.T) {
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "workflow_drop_cap"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	exec := func(what, sql string, args ...any) {
		t.Helper()
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		}); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// The tables of the Board part that keep a copy stand in with the two columns that are read.
	exec("The stand-ins could not be made", `
CREATE TABLE sprints (id text PRIMARY KEY, workflow_sha256 bytea NOT NULL);
CREATE TABLE project_stages (project_id text PRIMARY KEY, workflow_sha256 bytea NOT NULL)`)

	if err := db.Migrate(t.Context(), migrationsBefore(t, "0004_")); err != nil {
		t.Fatalf("The schema could not migrate to version 3: %v", err)
	}

	withKey := func(key string, value int) []byte { return withSetting(t, workflow.Shipped().Workflow, key, value) }
	old := withKey("lead_cap_points", 0)
	oldSum := sha256.Sum256(old)
	notJSON := []byte("This copy is not JSON.")
	notJSONSum := sha256.Sum256(notJSON)
	exec("The old copies could not be stored", "INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2), ($3, $4)",
		oldSum[:], old, notJSONSum[:], notJSON)
	exec("The sprints could not be stored", "INSERT INTO sprints VALUES ('s1', $1), ('s2', $2)", oldSum[:], notJSONSum[:])
	exec("The project's stage could not be stored", "INSERT INTO project_stages VALUES ('p1', $1)", oldSum[:])
	exec("The override could not be stored", `
INSERT INTO workflow_overrides (scope, repository_id, version, body, saved_at, save_id)
VALUES ('repository', 'r1', 1, $1, now(), 'save-1')`, withKey("leadCapPoints", 12))
	read := func(run func(context.Context, *store.ReadTx) error) {
		t.Helper()
		if err := db.Read(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	read(func(ctx context.Context, tx *store.ReadTx) error {
		if _, err := workflow.Kept(ctx, tx, oldSum[:]); err == nil || !strings.Contains(err.Error(), "lead_cap_points") {
			t.Errorf("Before the migration the old copy loaded with %v, want a refusal that names lead_cap_points.", err)
		}
		return nil
	})

	if err := db.Migrate(t.Context(), workflow.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	var sprintSum, otherSum, stageSum, override, kept []byte
	read(func(ctx context.Context, tx *store.ReadTx) error {
		if err := tx.QueryRow(ctx, "SELECT workflow_sha256 FROM sprints WHERE id = 's1'").Scan(&sprintSum); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT workflow_sha256 FROM sprints WHERE id = 's2'").Scan(&otherSum); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT workflow_sha256 FROM project_stages WHERE project_id = 'p1'").Scan(&stageSum); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT body FROM workflow_copies WHERE sha256 = $1", notJSONSum[:]).Scan(&kept); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT body FROM workflow_overrides WHERE repository_id = 'r1'").Scan(&override); err != nil {
			return err
		}
		loaded, err := workflow.Kept(ctx, tx, sprintSum)
		if err != nil {
			t.Errorf("The sprint's rewritten copy did not load: %v", err)
		} else if loaded.GetName() != workflow.Shipped().Workflow.GetName() || len(loaded.GetPhases()) != len(workflow.Shipped().Workflow.GetPhases()) {
			t.Errorf("The sprint's rewritten copy is %q with %d phases, want the shipped workflow.", loaded.GetName(), len(loaded.GetPhases()))
		}
		if _, err := workflow.Kept(ctx, tx, oldSum[:]); !errors.Is(err, workflow.ErrNoCopy) {
			t.Errorf("The old copy is still kept: %v", err)
		}
		return nil
	})
	if bytes.Equal(sprintSum, oldSum[:]) || !bytes.Equal(stageSum, sprintSum) {
		t.Error("The sprint and the project do not both keep the rewritten copy.")
	}
	if !bytes.Equal(otherSum, notJSONSum[:]) || !bytes.Equal(kept, notJSON) {
		t.Error("The copy that is not JSON was changed.")
	}
	if _, err := workflow.Parse(override); err != nil {
		t.Errorf("The rewritten override does not parse: %v", err)
	}
}

// migrationsBefore returns the migrations of the Workflow part whose files sort before the name from.
func migrationsBefore(t *testing.T, from string) store.Migrations {
	t.Helper()
	current := workflow.Migrations()
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, entry := range entries {
		if strings.Compare(entry.Name(), from) >= 0 {
			break
		}
		data, err := fs.ReadFile(current.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = &fstest.MapFile{Data: data}
	}
	return store.Migrations{Part: current.Part, Files: before}
}

// withSetting returns the JSON of a workflow with one more setting, as a file written before the
// setting left the workflow held it.
func withSetting(t *testing.T, w *webv1.Workflow, key string, value int) []byte {
	t.Helper()
	body, err := workflow.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(body, &file); err != nil {
		t.Fatal(err)
	}
	file["settings"].(map[string]any)[key] = value
	if body, err = json.MarshalIndent(file, "", "  "); err != nil {
		t.Fatal(err)
	}
	return body
}
