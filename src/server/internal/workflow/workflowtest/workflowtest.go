// Package workflowtest helps tests of other parts give a project another workflow.
package workflowtest

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Save stores the workflow as the approved global version that later runs use.
func Save(t testing.TB, db *store.Store, w *webv1.Workflow) {
	t.Helper()
	body, err := workflow.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflow.Parse(body); err != nil {
		t.Fatalf("The test's workflow is not valid: %v", err)
	}
	sum := sha256.Sum256(body)
	Exec(t, db, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('workflow', 'global', '', $1, coalesce((SELECT max(version) FROM definitions WHERE kind = 'workflow' AND scope = 'global' AND id = $1), 0) + 1,
    $2, $3, $4, 'approved', transaction_timestamp())`, w.GetId(), w.GetName(), body, sum[:])
}

// Run ends the open run of a project and starts one of the workflow.
func Run(t testing.TB, db *store.Store, projectID string, w *webv1.Workflow) {
	t.Helper()
	Save(t, db, w)
	Exec(t, db, "UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp() WHERE project_id = $1 AND state = 'open'", projectID)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return workflow.NewService(db).OpenRun(ctx, tx, projectID, w.GetId())
	}); err != nil {
		t.Fatalf("The run of %s did not start: %v", w.GetId(), err)
	}
}

// Adopt gives every project a run and every agent its assignment, as the server's start does.
func Adopt(t testing.TB, db *store.Store) {
	t.Helper()
	if err := db.Write(t.Context(), workflow.NewService(db).Adopt); err != nil {
		t.Fatalf("The agents got no assignment: %v", err)
	}
}

// Exec runs one statement in a write.
func Exec(t testing.TB, db *store.Store, query string, args ...any) {
	t.Helper()
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, query, args...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Caller gives an agent of a test the assignment that its role has in the shipped workflows, unless
// it has one. The test's tables of agents and projects can lack columns, or be missing: then the
// agent is the lead of a project.
func Caller(t testing.TB, db *store.Store, agentID string) {
	t.Helper()
	assign(t, db, agentID, "lead")
}

// Worker is Caller for the agent that a call names. Without a record it is a builder.
func Worker(t testing.TB, db *store.Store, agentID string) {
	t.Helper()
	assign(t, db, agentID, "builder")
}

func assign(t testing.TB, db *store.Store, agentID, fallback string) {
	t.Helper()
	var assigned bool
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM workflow_assignments WHERE agent_id = $1)", agentID).Scan(&assigned)
	}); err != nil {
		t.Fatal(err)
	}
	if assigned {
		return
	}
	read := func(fallback, query string, args ...any) string {
		value := fallback
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, query, args...).Scan(&value)
		}); err != nil {
			return fallback
		}
		return value
	}
	role := read(fallback, "SELECT coalesce(role, 'lead') FROM agents WHERE id = $1", agentID)
	if read("false", "SELECT CASE WHEN architecture_chat THEN 'true' ELSE 'false' END FROM agents WHERE id = $1", agentID) == "true" {
		role = "architecture"
	}
	project := read("test-project", "SELECT coalesce(project_id, 'test-project') FROM agents WHERE id = $1", agentID)
	id := workflow.BuildLoop
	switch read("", "SELECT coalesce(kind, '') FROM projects WHERE id = $1", project) {
	case "repository":
		id = "repository-agent"
	case "import":
		id = workflow.RepositoryImport
	}
	if read("", "SELECT coalesce(import_request_id, '') FROM projects WHERE id = $1", project) != "" {
		id = workflow.RepositoryImport
	}
	service := workflow.NewService(db)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		switch role {
		case "project_chat", "repository_chat", "global_chat", "architecture":
			_, err := service.AssignConversation(ctx, tx, agentID, "", strings.ReplaceAll(role, "_", "-"))
			return err
		}
		var open bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM workflow_runs WHERE project_id = $1 AND state = 'open')", project).Scan(&open); err != nil {
			return err
		}
		if !open {
			e, _ := workflow.ShippedWorkflow(id)
			if err := service.OpenRunOf(ctx, tx, project, "", e); err != nil {
				return err
			}
		}
		run, err := RunOf(ctx, tx, project)
		if err != nil {
			return err
		}
		_, err = service.Assign(ctx, tx, run, agentID, strings.ReplaceAll(role, "_", "-"), "", 0)
		return err
	}); err != nil {
		t.Fatalf("The agent %s got no assignment: %v", agentID, err)
	}
}

// RunOf returns the newest run of a project that no step started.
func RunOf(ctx context.Context, q workflow.Querier, projectID string) (id string, err error) {
	err = q.QueryRow(ctx, "SELECT id FROM workflow_runs WHERE project_id = $1 AND parent_run_id IS NULL ORDER BY started_at DESC, id DESC LIMIT 1", projectID).Scan(&id)
	return id, err
}

// OtherWork makes empty tables for the test runs, the test jobs and the action runs of a test without those
// parts. A limit counts them by their state there.
func OtherWork(t testing.TB, db *store.Store) {
	t.Helper()
	Exec(t, db, "CREATE TABLE test_runs (id text PRIMARY KEY, finished_at timestamptz)")
	Exec(t, db, "CREATE TABLE test_jobs (id text PRIMARY KEY, run_id text, state text NOT NULL, stop_requested boolean NOT NULL DEFAULT false, stop_sent boolean NOT NULL DEFAULT false, left_running boolean NOT NULL DEFAULT false)")
	Exec(t, db, "CREATE TABLE action_runs (id text PRIMARY KEY, state smallint NOT NULL)")
}

// RoleTexts makes the empty table of the owner's role texts, for a test without the Roles part.
func RoleTexts(t testing.TB, db *store.Store) {
	t.Helper()
	Exec(t, db, "CREATE TABLE role_texts (role integer PRIMARY KEY, text text NOT NULL)")
}
