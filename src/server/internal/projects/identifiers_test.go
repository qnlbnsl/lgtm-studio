package projects_test

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const insertIdentifierRepository = `
INSERT INTO repositories (id, name, main_branch, remote_omitted)
VALUES ($1, $2, 'main', false)
RETURNING coalesce(to_jsonb(repositories)->>'letters', '')`

const insertIdentifierProject = `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, 'folder', 'machine', $1, 'Project', 'A goal.')
RETURNING coalesce(to_jsonb(projects)->>'code', '')`

func TestRepositoryAndProjectIdentifiers(t *testing.T) {
	_, db, _ := authtest.ClockStore(t, time.Now(), projects.Migrations())
	repository := func(id, name, want string) {
		t.Helper()
		if got := storetest.Scalar[string](t, db, insertIdentifierRepository, id, name); got != want {
			t.Fatalf("Repository %q received letters %q, want %q.", id, got, want)
		}
	}
	project := func(id, repo, want string) {
		t.Helper()
		if got := storetest.Scalar[string](t, db, insertIdentifierProject, id, repo); got != want {
			t.Fatalf("Project %q received code %q, want %q.", id, got, want)
		}
	}

	repository("first", "lake-shore", "LS")
	repository("second", "long-slope", "LA")
	repository("third", "ẖ-ß", "HS")
	storetest.Exec(t, db, "DELETE FROM repositories WHERE id = 'second'")
	repository("replacement", "long-slope", "LB")

	project("work-first", "first", "A01")
	project("work-other", "replacement", "A01")
	storetest.Exec(t, db, "UPDATE projects SET name = 'Renamed', archived = true, deleted = true WHERE id = 'work-first'")
	project("work-next", "first", "A02")
	if got := storetest.Scalar[string](t, db, "SELECT code FROM projects WHERE id = 'work-first'"); got != "A01" {
		t.Fatalf("The renamed and removed project has code %q, want A01.", got)
	}
	storetest.Exec(t, db, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
SELECT 'fill-' || n, 'replacement', 'folder', 'machine', 'fill-' || n, 'Project', 'A goal.'
FROM generate_series(2, 99) AS n`)
	project("work-rollover", "replacement", "B01")

	for _, change := range []string{
		"UPDATE repositories SET letters = 'ZZ' WHERE id = 'first'",
		"UPDATE projects SET code = 'Z99' WHERE id = 'work-first'",
	} {
		_, err := db.Exec(t.Context(), change)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("The database allowed a change to an identifier or returned the wrong error. %v", err)
		}
	}
}

func TestExistingRepositoryAndProjectIdentifiers(t *testing.T) {
	current := projects.Migrations()
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	oldFiles := fstest.MapFS{}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), "_identifiers.sql") {
			break
		}
		data, err := fs.ReadFile(current.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		oldFiles[entry.Name()] = &fstest.MapFile{Data: data}
	}
	previous := store.Migrations{Part: current.Part, Files: oldFiles}
	db, observer, _ := authtest.ClockStore(t, time.Now(), previous)
	storetest.Exec(t, observer, `
INSERT INTO repositories (id, name, main_branch, remote_omitted, removed)
VALUES ('second', 'lake-shore', 'main', false, false), ('first', 'lake-shore', 'main', false, true);
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, archived, deleted)
VALUES ('two', 'second', 'folder', 'machine', 'lead-two', 'Project', 'A goal.', false, false),
       ('one', 'second', 'folder', 'machine', 'lead-one', 'Project', 'A goal.', true, true)`)
	if err := db.Migrate(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	if got := storetest.Scalar[[]string](t, observer, "SELECT array_agg(letters ORDER BY id) FROM repositories"); len(got) != 2 || got[0] != "LS" || got[1] != "LA" {
		t.Fatalf("The migration assigned repository letters %v, want LS and LA in identifier order.", got)
	}
	if got := storetest.Scalar[[]string](t, observer, "SELECT array_agg(code ORDER BY id) FROM projects"); len(got) != 2 || got[0] != "A01" || got[1] != "A02" {
		t.Fatalf("The migration assigned project codes %v, want A01 and A02 in identifier order.", got)
	}
	if got := storetest.Scalar[string](t, observer, insertIdentifierProject, "three", "second"); got != "A03" {
		t.Fatalf("The first new project received code %q, want A03.", got)
	}
}

func TestProjectIdentifiersConcurrentAndRolledBack(t *testing.T) {
	db, observer, _ := authtest.ClockStore(t, time.Now(), projects.Migrations())
	// The store hides every error of a write except a declared one.
	forcedRollback := store.NewDomainError("The fixture rolls back the assigned identifier.")
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var letters string
		if err := tx.QueryRow(ctx, insertIdentifierRepository, "temporary", "map-site").Scan(&letters); err != nil {
			return err
		}
		if letters != "MS" {
			t.Fatalf("The temporary repository received letters %q, want MS.", letters)
		}
		return forcedRollback
	})
	if !errors.Is(err, forcedRollback) {
		t.Fatalf("The repository write did not reach the rollback. %v", err)
	}

	run := func(sql string, first, second []string) {
		t.Helper()
		type result struct {
			value string
			err   error
		}
		insert := func(args []string) result {
			var r result
			r.err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, sql, args[0], args[1]).Scan(&r.value)
			})
			return r
		}
		a := storetest.Start(t, func() result { return insert(first) })
		b := storetest.Start(t, func() result { return insert(second) })
		gotA, gotB := a.Wait(t), b.Wait(t)
		if gotA.err != nil || gotB.err != nil || gotA.value == gotB.value || gotA.value == "" || gotB.value == "" {
			t.Fatalf("The concurrent inserts did not succeed with distinct identifiers. %v, %v.", gotA, gotB)
		}
	}
	run(insertIdentifierRepository, []string{"first", "map-site"}, []string{"second", "map-site"})
	if got := storetest.Scalar[int](t, observer, "SELECT count(*) FROM repositories WHERE letters = 'MS'"); got != 1 {
		t.Fatalf("The rolled-back letters were not reassigned. Found %d repositories with MS.", got)
	}

	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var code string
		if err := tx.QueryRow(ctx, insertIdentifierProject, "temporary", "first").Scan(&code); err != nil {
			return err
		}
		return forcedRollback
	}); !errors.Is(err, forcedRollback) {
		t.Fatalf("The project write did not reach the rollback. %v", err)
	}
	run(insertIdentifierProject, []string{"work-first", "first"}, []string{"work-second", "first"})
	if got := storetest.Scalar[int](t, observer, "SELECT count(*) FROM projects WHERE code IN ('A01', 'A02')"); got != 2 {
		t.Fatalf("The committed projects did not get A01 and A02. Found %d.", got)
	}

	// The counter keeps its number even if a project row is physically removed.
	storetest.Exec(t, observer, "DELETE FROM projects WHERE id = 'work-first'")
	if got := storetest.Scalar[string](t, observer, insertIdentifierProject, "work-third", "first"); got != "A03" {
		t.Fatalf("The third committed project received code %q, want A03.", got)
	}
}
