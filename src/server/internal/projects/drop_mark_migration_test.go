package projects_test

import (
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
)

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

// TestMigrationDropsTheAttachmentMark upgrades a database at version 17 with an attached folder
// that holds a mark: migration 18 keeps the folder's row and drops the column of the mark (issue
// 2033). The migration follows the project codes of migration 17, so the merged manifest loads.
// Migration 19 seeds the root commits of each folder and repository from its first commit.
func TestMigrationDropsTheAttachmentMark(t *testing.T) {
	t.Parallel()
	previous := projectMigrationsBefore(t, "0018_")
	db, observer, _ := authtest.ClockStore(t, time.Now(), previous)
	if got := storetest.Scalar[int](t, observer, "SELECT version FROM schema_migrations WHERE part = 'projects'"); got != 17 {
		t.Fatalf("The fixture database records Projects version %d, want 17.", got)
	}
	storetest.Exec(t, observer, insertIdentifierRepository, "marked", "lake-shore")
	storetest.Exec(t, observer, `UPDATE repositories SET first_commit = 'first-commit' WHERE id = 'marked'`)
	storetest.Exec(t, observer, insertIdentifierRepository, "unborn", "mill-stream")
	storetest.Exec(t, observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ('unborn-folder', 'unborn', 'machine', '/work/unborn')`)
	storetest.Exec(t, observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, attachment_mark)
VALUES ('folder', 'marked', 'machine', '/work/marked', 'first-commit', '0123456789abcdef0123456789abcdef')`)
	if err := db.Migrate(t.Context(), projects.Migrations()); err != nil {
		t.Fatal(err)
	}
	if !storetest.Scalar[bool](t, observer, `
SELECT EXISTS (SELECT FROM repository_folders WHERE id = 'folder' AND repository_id = 'marked' AND machine_id = 'machine'
    AND resolved_path = '/work/marked' AND first_commit = 'first-commit')`) {
		t.Fatal("The migration did not keep the attached folder's row.")
	}
	if storetest.Scalar[bool](t, observer, `
SELECT EXISTS (SELECT FROM information_schema.columns WHERE table_name = 'repository_folders' AND column_name = 'attachment_mark')`) {
		t.Fatal("The migration kept the column of the attachment mark.")
	}
	if got := storetest.Scalar[int](t, observer, "SELECT version FROM schema_migrations WHERE part = 'projects'"); got != expectedProjectsVersion {
		t.Fatalf("The upgraded database records Projects version %d, want %d.", got, expectedProjectsVersion)
	}
	got := storetest.Scalar[[]string](t, observer, `
SELECT ARRAY(SELECT id || '=' || array_to_string(root_commits, ',') FROM repository_folders ORDER BY id)
    || ARRAY(SELECT id || '=' || array_to_string(root_commits, ',') FROM repositories ORDER BY id)`)
	if want := []string{"folder=first-commit", "unborn-folder=", "marked=first-commit", "unborn="}; !slices.Equal(got, want) {
		t.Fatalf("The upgraded rows hold the roots %v, want %v.", got, want)
	}
}
