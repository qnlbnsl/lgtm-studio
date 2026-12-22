package projects_test

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The internal project that holds a repository's agent has the code ZZZ and uses up no code of the
// sequence, so the first project that the owner creates in a repository is A01 (issue 1627, the
// owner's decision of 2026-12-06).
const insertRepositoryProject = `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, archived)
VALUES ($1, $2, 'folder', 'machine', $1, 'Repository', 'A goal.', 'repository', $3)
RETURNING code`

func TestRepositoryProjectHasCodeZZZ(t *testing.T) {
	t.Parallel()
	_, db, _ := authtest.ClockStore(t, time.Now(), projects.Migrations())
	storetest.Exec(t, db, insertIdentifierRepository, "first", "lake-shore")
	if got := storetest.Scalar[string](t, db, insertRepositoryProject, "agent-home", "first", false); got != "ZZZ" {
		t.Fatalf("The repository's internal project received code %q, want ZZZ.", got)
	}
	if got := storetest.Scalar[string](t, db, insertIdentifierProject, "work-first", "first"); got != "A01" {
		t.Fatalf("The first work project received code %q, want A01.", got)
	}
	// A repository project of a removed machine stays archived, and the next one has the same code.
	storetest.Exec(t, db, "UPDATE projects SET archived = true WHERE id = 'agent-home'")
	if got := storetest.Scalar[string](t, db, insertRepositoryProject, "agent-home-2", "first", false); got != "ZZZ" {
		t.Fatalf("The second internal project received code %q, want ZZZ.", got)
	}
	if got := storetest.Scalar[string](t, db, insertIdentifierProject, "work-second", "first"); got != "A02" {
		t.Fatalf("The second work project received code %q, want A02.", got)
	}
}

func TestMigrationGivesInternalProjectsCodeZZZ(t *testing.T) {
	t.Parallel()
	current := projects.Migrations()
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	oldFiles := fstest.MapFS{}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "0017_") {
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
	storetest.Exec(t, observer, insertIdentifierRepository, "first", "lake-shore")
	storetest.Exec(t, observer, insertRepositoryProject, "agent-old", "first", true)
	storetest.Exec(t, observer, insertRepositoryProject, "agent-home", "first", false)
	storetest.Exec(t, observer, insertIdentifierProject, "work-first", "first")
	// A repository whose only project is its internal one gets its counter back (review round 1,
	// finding 5).
	storetest.Exec(t, observer, insertIdentifierRepository, "second", "mill-stream")
	storetest.Exec(t, observer, insertRepositoryProject, "agent-second", "second", false)
	if err := db.Migrate(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	got := storetest.Scalar[[]string](t, observer, "SELECT array_agg(id || '=' || code ORDER BY id) FROM projects")
	want := []string{"agent-home=ZZZ", "agent-old=ZZZ", "agent-second=ZZZ", "work-first=A03"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("After the migration the projects have the codes %v, want %v.", got, want)
	}
	if got := storetest.Scalar[string](t, observer, insertIdentifierProject, "work-next", "first"); got != "A04" {
		t.Fatalf("The next work project received code %q, want A04.", got)
	}
	if got := storetest.Scalar[string](t, observer, insertIdentifierProject, "work-second", "second"); got != "A01" {
		t.Fatalf("The first work project of the repository with only its internal project received code %q, want A01.", got)
	}
}
