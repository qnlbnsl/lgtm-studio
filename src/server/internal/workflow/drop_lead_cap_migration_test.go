package workflow_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// TestMigrationDropsTheLeadCapFromStoredBodies upgrades a Workflow database at version 3 that holds
// a sprint's and a project's kept copy of the shipped workflow before this change, with
// "lead_cap_points": 0, a copy of it whose design steps the owner edited, a
// repository's override with leadCapPoints, a copy and an override that were valid at exactly the
// limit of a body, and a copy that is not JSON. Migration 4 removes the key from every body (the
// owner's decision of 2026-12-06, issue 1635): the sprint and the project keep the rewritten copy
// under its new SHA-256 and workflow.Kept loads it as the shipped workflow before the mockup gate.
// The edited copy keeps its own design steps and gets the shipped build steps. The bodies at the
// limit are rewritten within it, the overrides parse, and the copy that is not JSON stays as it was.
func TestMigrationDropsTheLeadCapFromStoredBodies(t *testing.T) {
	t.Parallel()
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
	// The shipped file at revision 04a905fa, the last before the decision, is the copy that a sprint
	// and a project kept: its cap is 0, its sizing step sizes in points and Build assigns up to the cap.
	old, err := os.ReadFile("testdata/build-loop-04a905fa.json")
	if err != nil {
		t.Fatal(err)
	}
	oldSum := sha256.Sum256(old)
	// A copy whose step of 2 Design and teams the owner edited keeps that step, and its unedited
	// Build gets the shipped steps of this change.
	var file map[string]any
	if err := json.Unmarshal(old, &file); err != nil {
		t.Fatal(err)
	}
	var originalPlan string
	const ownSteps = "Split by domain -> Sized in points: our own way of sizing\n"
	for _, phase := range file["phases"].([]any) {
		entry := phase.(map[string]any)
		switch entry["id"] {
		case "design":
			entry["steps"] = ownSteps
		case "plan":
			// Migration 4 preserved the original plan steps.
			originalPlan = entry["steps"].(string)
		}
	}
	edited, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	editedSum := sha256.Sum256(edited)
	exec("The edited copy could not be stored", "INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2)", editedSum[:], edited)
	notJSON := []byte("This copy is not JSON.")
	notJSONSum := sha256.Sum256(notJSON)
	exec("The old copies could not be stored", "INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2), ($3, $4)",
		oldSum[:], old, notJSONSum[:], notJSON)
	full := atTheLimit(t, "lead_cap_points")
	fullSum := sha256.Sum256(full)
	exec("The copy at the limit could not be stored", "INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2)", fullSum[:], full)
	exec("The sprints could not be stored", "INSERT INTO sprints VALUES ('s1', $1), ('s2', $2), ('s3', $3), ('s4', $4)",
		oldSum[:], notJSONSum[:], fullSum[:], editedSum[:])
	exec("The project's stage could not be stored", "INSERT INTO project_stages VALUES ('p1', $1)", oldSum[:])
	exec("The override could not be stored", `
INSERT INTO workflow_overrides (scope, repository_id, version, body, saved_at, save_id)
VALUES ('repository', 'r1', 1, $1, now(), 'save-1'), ('repository', 'r2', 1, $2, now(), 'save-2')`,
		withKey("leadCapPoints", 12), atTheLimit(t, "leadCapPoints"))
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
	// Migration 4 shipped the sizing changes. Its kept copies predate the mockup approval gate.
	sizingWorkflow := proto.CloneOf(workflow.Shipped().Workflow)
	sizingWorkflow.Settings.MockupApprovalBeforePlanning = false
	// Existing copies keep their instructions from before the tool names changed.
	for _, phase := range sizingWorkflow.Phases {
		phase.Steps = strings.NewReplacer(
			"skills and summarize the results", "skills, grades into the model ledger",
			"run_tests and read_test_run;", "lgtm check;",
			"Summarize the evidence for each task", "Grade each task, update the model ledger",
		).Replace(phase.Steps)
	}
	workflow.Phase(sizingWorkflow, "plan").Steps = originalPlan
	design := workflow.Phase(sizingWorkflow, "design")
	design.Steps = strings.NewReplacer(
		"yes: record screens_change true with write_end_result, then make mockups from the agreed page", "yes: make mockups from the agreed page",
		"Open and approve the design [OWNER]", "Open mockups [OWNER]",
		"no: record screens_change false with write_end_result", "no",
	).Replace(design.GetSteps())

	var sprintSum, otherSum, stageSum, fullAfter, override, fullOverride, kept []byte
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
		if err := tx.QueryRow(ctx, "SELECT body FROM workflow_overrides WHERE repository_id = 'r2'").Scan(&fullOverride); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT workflow_sha256 FROM sprints WHERE id = 's3'").Scan(&fullAfter); err != nil {
			return err
		}
		if _, err := workflow.Kept(ctx, tx, fullAfter); err != nil || bytes.Equal(fullAfter, fullSum[:]) {
			t.Errorf("The sprint's copy at the limit was not rewritten into one that loads: %v", err)
		}
		loaded, err := workflow.Kept(ctx, tx, sprintSum)
		if err != nil {
			t.Errorf("The sprint's rewritten copy did not load: %v", err)
		} else if !proto.Equal(loaded, sizingWorkflow) {
			t.Errorf("The sprint's rewritten copy differs from the workflow shipped with migration 4: its design steps are %q.",
				workflow.Phase(loaded, "design").GetSteps())
		}
		var editedAfter []byte
		if err := tx.QueryRow(ctx, "SELECT workflow_sha256 FROM sprints WHERE id = 's4'").Scan(&editedAfter); err != nil {
			return err
		}
		own, err := workflow.Kept(ctx, tx, editedAfter)
		if err != nil {
			t.Errorf("The edited copy did not load: %v", err)
		} else if workflow.Phase(own, "design").GetSteps() != ownSteps ||
			workflow.Phase(own, "build").GetSteps() != workflow.Phase(sizingWorkflow, "build").GetSteps() {
			t.Errorf("The edited copy has the design steps %q and other build steps than the shipped ones; want its own design steps and the shipped build steps.",
				workflow.Phase(own, "design").GetSteps())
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
	if _, err := workflow.Parse(fullOverride); err != nil {
		t.Errorf("The rewritten override at the limit does not parse: %v", err)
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

// atTheLimit returns a workflow file of exactly workflow.MaxFileBytes in compact JSON that was valid
// while the setting key existed: the shipped workflow with the setting, and the steps of its phases
// filled up within the limit of a phase's steps.
func atTheLimit(t *testing.T, key string) []byte {
	t.Helper()
	w := named("At the limit")
	encode := func() []byte {
		body, err := workflow.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		var file map[string]any
		if err := json.Unmarshal(body, &file); err != nil {
			t.Fatal(err)
		}
		file["settings"].(map[string]any)[key] = 0
		var out bytes.Buffer
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(file); err != nil {
			t.Fatal(err)
		}
		return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
	}
	missing := workflow.MaxFileBytes - len(encode())
	for _, phase := range w.GetPhases() {
		room := min(workflow.MaxStepsBytes-len(phase.GetSteps()), missing)
		phase.Steps += strings.Repeat("x", room)
		missing -= room
	}
	body := encode()
	if missing != 0 || len(body) != workflow.MaxFileBytes {
		t.Fatalf("The file at the limit has %d bytes, want %d.", len(body), workflow.MaxFileBytes)
	}
	return body
}
