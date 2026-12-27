package projects_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestOneImportProjectForARepository holds the database rule behind the owner's import action: a
// repository has at most one unfinished import project that is neither archived nor deleted.
func TestOneImportProjectForARepository(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	insert := func(project, lead string) error {
		_, err := f.observer.Exec(t.Context(), `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target)
VALUES ($1, $2, $3, $4, $5, 'Import', 'Document the repository.', 'import', 'lgtm/import-' || $1, 'main')`,
			project, f.repository, f.main, f.machine, lead)
		return err
	}
	first := mergeID(t)
	if err := insert(first, mergeID(t)); err != nil {
		t.Fatalf("The first import project was refused: %v", err)
	}
	var refusal *pgconn.PgError
	if err := insert(mergeID(t), mergeID(t)); !errors.As(err, &refusal) || refusal.Code != "23505" {
		t.Fatalf("A second live import project for the repository was stored or failed otherwise: %v", err)
	}
	f.exec(t, "UPDATE projects SET import_status=2 WHERE id = $1", first)
	second := mergeID(t)
	if err := insert(second, mergeID(t)); err != nil {
		t.Fatal("complete import blocked a later import", err)
	}
	f.exec(t, "UPDATE projects SET archived = true WHERE id = $1", second)
	if err := insert(mergeID(t), mergeID(t)); err != nil {
		t.Fatalf("An import project after an archived one was refused: %v", err)
	}
}

// projectMigrationsBefore returns the Projects migrations whose names sort before prefix.
func projectMigrationsBefore(t *testing.T, prefix string) store.Migrations {
	t.Helper()
	current := projects.Migrations()
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, entry := range entries {
		if strings.Compare(entry.Name(), prefix) >= 0 {
			break
		}
		data, err := fs.ReadFile(current.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = &fstest.MapFile{Data: data}
	}
	return store.Migrations{Part: current.Part, Files: files}
}

// TestImportKindMigrationKeepsTheNewestLiveImport upgrades a database at version 36 that holds
// two live imports for one repository. The newest stays live as an import project and the older
// one is archived, so the unique index can exist.
func TestImportKindMigrationKeepsTheNewestLiveImport(t *testing.T) {
	t.Parallel()
	db, observer, _ := authtest.ClockStore(t, time.Now(), projectMigrationsBefore(t, "0037_"))
	// The fixture needs no machine, folder or agent, so the references of the table are dropped.
	storetest.Exec(t, observer, `
DO $$ DECLARE c text; BEGIN
    FOR c IN SELECT conname FROM pg_constraint WHERE conrelid = 'projects'::regclass AND contype = 'f' LOOP
        EXECUTE format('ALTER TABLE projects DROP CONSTRAINT %I', c);
    END LOOP;
END $$`)
	storetest.Exec(t, observer, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('r', 'Sample', 'main', false)`)
	const project = `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch, kind, merge_target, import_request_id)
VALUES ($1, 'r', 'f', 'm', $2, 'P', 'G', 'b', 'work', 'main', $3)`
	storetest.Exec(t, observer, project, "p1", "a1", nil)
	storetest.Exec(t, observer, project, "p2", "a2", "request-old")
	storetest.Exec(t, observer, project, "p3", "a3", "request-new")
	if err := db.Migrate(t.Context(), projects.Migrations()); err != nil {
		t.Fatal(err)
	}
	got := storetest.Scalar[[]string](t, observer, "SELECT ARRAY(SELECT id || '=' || kind || '=' || archived FROM projects ORDER BY id)")
	if want := []string{"p1=work=false", "p2=import=true", "p3=import=false"}; !slices.Equal(got, want) {
		t.Fatalf("The upgraded projects are %v, want %v.", got, want)
	}
}
