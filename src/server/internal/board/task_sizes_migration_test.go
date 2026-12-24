package board

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// TestMigrationDropsTaskPoints upgrades a Board database at version 10 that holds a task with points
// and a task without a complexity. Migration 11 drops the column of points, stores the task without
// a complexity as medium, and from then on refuses a task without one (the owner's decision of
// 2026-12-06, issue 1635). The other checks of a task's fields stay.
func TestMigrationDropsTaskPoints(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "board_sizes"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	exec := func(what, sql string, args ...any) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	// The stand-ins of the tables of the Projects and Agents parts, as newFixture makes them.
	if err := exec("stand-ins", `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    goal text NOT NULL DEFAULT 'The goal of the project.', deleted boolean NOT NULL DEFAULT false, code text NOT NULL);
CREATE TABLE repositories (id text PRIMARY KEY, letters text NOT NULL);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	if err := db.Migrate(t.Context(), workflow.Migrations(), roles.Migrations(), migrationsBefore(t, Migrations(), "0011_")); err != nil {
		t.Fatalf("The schema could not migrate to version 10: %v", err)
	}
	if err := exec("old tasks", `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256)
VALUES ('s1', 'p1', 'r1', 1, 'One', 'The goal.', 2, 'plan', 1, 1, '{}', '', decode(repeat('ab', 32), 'hex'));
INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, points, complexity,
    state, added_by_owner)
VALUES ('t1', 'p1', 's1', 1, 'Unsized', 'Build it.', 1, '{}', '{}', '', 5, 0, 'queued', false),
    ('t2', 'p1', 's1', 2, 'High', 'Build it.', 1, '{}', '{}', '', 8, 3, 'queued', false)`); err != nil {
		t.Fatalf("The tasks of version 10 could not be stored: %v", err)
	}

	if err := db.Migrate(t.Context(), workflow.Migrations(), roles.Migrations(), Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	var hasPoints bool
	var sizes string
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM information_schema.columns WHERE table_name = 'tasks' AND column_name = 'points')`).Scan(&hasPoints); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT string_agg(id || '=' || complexity, ',' ORDER BY id) FROM tasks").Scan(&sizes)
	}); err != nil {
		t.Fatal(err)
	}
	if hasPoints {
		t.Error("The migration kept the column of a task's points.")
	}
	if sizes != "t1=2,t2=3" {
		t.Errorf("The upgraded tasks hold the sizes %s, want t1=2,t2=3.", sizes)
	}
	insert := func(complexity int, title string) error {
		return exec("a new task", `
INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, complexity,
    state, added_by_owner)
VALUES ('t3', 'p1', 's1', 3, $2, 'Build it.', 1, '{}', '{}', '', $1, 'queued', false)`, complexity, title)
	}
	if err := insert(0, "No size"); err == nil {
		t.Error("A task without a complexity was stored.")
	}
	if err := insert(1, ""); err == nil {
		t.Error("A task with a blank title was stored.")
	}
	if err := insert(1, "Low"); err != nil {
		t.Errorf("A low task was refused: %v", err)
	}
}

// migrationsBefore returns the migrations of a part whose files sort before the name from.
func migrationsBefore(t *testing.T, part store.Migrations, from string) store.Migrations {
	t.Helper()
	entries, err := fs.ReadDir(part.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, entry := range entries {
		if strings.Compare(entry.Name(), from) >= 0 {
			break
		}
		data, err := fs.ReadFile(part.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = &fstest.MapFile{Data: data}
	}
	return store.Migrations{Part: part.Part, Files: before}
}
