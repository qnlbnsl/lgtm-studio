package testruns

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestMigrationKeepsNoReasonOfAMarkFailure upgrades a database at Test runs version 4 with a run
// that errored because its folder lacked the attachment mark. Migration 5 keeps the run without a
// reason, because that failure says neither that the folder was gone nor that it held another
// repository (review of issue 2033).
func TestMigrationKeepsNoReasonOfAMarkFailure(t *testing.T) {
	t.Parallel()
	current := Migrations()
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, entry := range entries {
		if strings.Compare(entry.Name(), "0005_") >= 0 {
			break
		}
		data, err := fs.ReadFile(current.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = &fstest.MapFile{Data: data}
	}
	parts := []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), agents.Migrations()}
	s, observer, _ := authtest.ClockStore(t, time.Now(), append(parts, store.Migrations{Part: current.Part, Files: before})...)
	storetest.Exec(t, observer, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repository', 'lake', 'main', false)`)
	storetest.Exec(t, observer, `
INSERT INTO test_runs (id, repository_id, class, scope, tree_id, with_changes, source_bytes, source_sha256, definition,
    definition_sha256, definition_differs, state, finished_at, failure)
VALUES ('run', 'repository', 'check', 1, 'tree', false, 0, '\x00', '', decode(repeat('00', 32), 'hex'), false,
    'errored', clock_timestamp(), 'folder_changed')`)
	if err := s.Migrate(t.Context(), append(parts, current)...); err != nil {
		t.Fatal(err)
	}
	if got := storetest.Scalar[string](t, observer, `SELECT coalesce(failure, 'none') FROM test_runs WHERE id = 'run'`); got != "none" {
		t.Fatalf("The upgraded run keeps the reason %q, want none.", got)
	}
}
