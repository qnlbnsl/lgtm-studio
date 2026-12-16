package projects_test

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestSprintFiveProjectSchema(t *testing.T) {
	at := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
	s, observer, _ := authtest.ClockStore(t, at)
	// Each case can run alone, so the parent applies the manifest once (issue 1728).
	if err := s.Migrate(t.Context(), projects.Migrations()); err != nil {
		t.Fatal("The Projects manifest could not be applied before the schema cases.")
	}
	t.Run("Manifest", func(t *testing.T) {
		// The parent applied the manifest already, so both runs repeat an application.
		for run := 1; run <= 2; run++ {
			if err := s.Migrate(t.Context(), projects.Migrations()); err != nil {
				t.Fatalf("Projects manifest application %d failed.", run)
			}
			if version := storetest.Scalar[int](t, observer,
				"SELECT version FROM schema_migrations WHERE part = 'projects'"); version != 27 {
				// Sprint 6 adds the table of folder holds as migration 3, stage 1 the kinds of a project as 4 and the plan as 7,
				// stage 2 the read-only folders of a project as 9 and the lead settings of sprint I as 10, and the
				// settings of a project of sprint B as 11, the GitHub delivery of a merge review as 12, removed machine names as 13, and removed repositories as 14.
				// Migration 15 assigns the permanent repository letters and project codes, migration 16 adds the attachment mark of a folder, and migration 17 gives a repository's internal project the code ZZZ.
				// Migration 18 removes the attachment mark again, and migration 19 adds the root commits of a
				// folder and a repository (issue 2033), and migration 20 allows the merge refusals of that rule.
				// Migration 21 drops a lead's cap of points (issue 1635). The guided first run of 2026-12-07 adds
				// the folder scans as migration 22, the refusals of a chosen parent folder as 23, and a set-up
				// without an agent as 24, portable imports as 25, import projects as 26 and the required import key as 27.
				t.Errorf("Projects manifest application %d recorded version %d, want 27.", run, version)
			}
			if !storetest.Scalar[bool](t, observer, "SELECT to_regclass('projects') IS NOT NULL") {
				t.Errorf("Projects manifest application %d left the projects table absent.", run)
			}
		}
	})
	t.Run("UniqueHolder", func(t *testing.T) {
		requireSprintFiveColumns(t, observer, "repository_folders", "held_by_agent_id")
		repositoryID := seedSprintFiveRepository(t, observer)
		otherRepositoryID := seedSprintFiveRepository(t, observer)
		const insert = `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, held_by_agent_id)
VALUES ($1, $2, $3, $4, $5)`
		holder := projectMigrationID(t)
		execProjectMigrationSQL(t, observer, insert, projectMigrationID(t), repositoryID, projectMigrationID(t), "/work/one", holder)
		execProjectMigrationSQL(t, observer, insert, projectMigrationID(t), repositoryID, projectMigrationID(t), "/work/two", nil)
		execProjectMigrationSQL(t, observer, insert, projectMigrationID(t), otherRepositoryID, projectMigrationID(t), "/work/three", nil)
		rejectProjectMigrationSQL(t, observer, "23505", insert, projectMigrationID(t), otherRepositoryID, projectMigrationID(t), "/work/four", holder)

		// A saved first commit does not lift the uniqueness of the holder (issue 1727).
		const insertWithCommit = `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, held_by_agent_id, first_commit)
VALUES ($1, $2, $3, $4, $5, $6)`
		committedHolder := projectMigrationID(t)
		execProjectMigrationSQL(t, observer, insertWithCommit,
			projectMigrationID(t), repositoryID, projectMigrationID(t), "/work/five", committedHolder, "first-commit")
		rejectProjectMigrationSQL(t, observer, "23505", insertWithCommit,
			projectMigrationID(t), otherRepositoryID, projectMigrationID(t), "/work/six", committedHolder, "other-commit")
		rejectProjectMigrationSQL(t, observer, "23505", insertWithCommit,
			projectMigrationID(t), otherRepositoryID, projectMigrationID(t), "/work/seven", committedHolder, nil)
		rejectProjectMigrationSQL(t, observer, "23505", insertWithCommit,
			projectMigrationID(t), otherRepositoryID, projectMigrationID(t), "/work/eight", holder, "first-commit")
	})
	t.Run("HistoricalReferences", func(t *testing.T) {
		requireSprintFiveColumns(t, observer, "projects",
			"id", "repository_id", "folder_id", "machine_id", "lead_agent_id", "name", "goal", "branch")
		requireSprintFiveColumns(t, observer, "repository_folders", "held_by_agent_id")
		repositoryID := seedSprintFiveRepository(t, observer)
		id, folderID, machineID, leadID := projectMigrationID(t), projectMigrationID(t), projectMigrationID(t), projectMigrationID(t)
		execProjectMigrationSQL(t, observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, held_by_agent_id)
VALUES ($1, $2, $3, '/work/held', $4)`, folderID, repositoryID, machineID, leadID)

		const insert = `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, 'Sample project', '  Save the exact goal.  ')`
		execProjectMigrationSQL(t, observer, insert, id, repositoryID, folderID, machineID, leadID)
		rejectProjectMigrationSQL(t, observer, "23505", insert, id, repositoryID, folderID, machineID, projectMigrationID(t))
		rejectProjectMigrationSQL(t, observer, "23505", insert, projectMigrationID(t), repositoryID, folderID, machineID, leadID)
		rejectProjectMigrationSQL(t, observer, "23503", insert, projectMigrationID(t), projectMigrationID(t), folderID, machineID, projectMigrationID(t))
		if !storetest.Scalar[bool](t, observer, "SELECT branch IS NULL FROM projects WHERE id = $1", id) {
			t.Fatal("A project without a reported branch must store an absent branch.")
		}
		execProjectMigrationSQL(t, observer, "UPDATE projects SET branch = 'topic' WHERE id = $1", id)
		execProjectMigrationSQL(t, observer, "DELETE FROM repository_folders WHERE id = $1", folderID)
		if !storetest.Scalar[bool](t, observer, `
SELECT NOT EXISTS (SELECT FROM repository_folders WHERE id = $3)
   AND EXISTS (
       SELECT FROM projects
       WHERE id = $1 AND repository_id = $2 AND folder_id = $3 AND machine_id = $4 AND lead_agent_id = $5
         AND name = 'Sample project' AND goal = '  Save the exact goal.  ' AND branch = 'topic'
   )`, id, repositoryID, folderID, machineID, leadID) {
			t.Fatal("Deleting the held folder did not preserve the project and its historical identifiers.")
		}
		rejectProjectMigrationSQL(t, observer, "23503", "DELETE FROM repositories WHERE id = $1", repositoryID)
	})
	t.Run("CreationOperations", func(t *testing.T) {
		testSprintFiveCreationStorage(t, observer, at)
	})
	t.Run("Indexes", func(t *testing.T) {
		testSprintFiveIndexes(t, observer)
	})
	t.Run("AttachmentEvidence", testSprintFiveAttachmentEvidence)
}

func requireSprintFiveColumns(t *testing.T, observer *pgx.Conn, table string, columns ...string) {
	t.Helper()
	if got := storetest.Scalar[int](t, observer, `
SELECT count(*) FROM pg_attribute
WHERE attrelid = to_regclass($1) AND attnum > 0 AND NOT attisdropped AND attname::text = ANY ($2::text[])`, table, columns); got != len(columns) {
		t.Fatalf("The Projects migration is missing required columns on %s.", table)
	}
}

func seedSprintFiveRepository(t *testing.T, observer *pgx.Conn) string {
	t.Helper()
	id := projectMigrationID(t)
	execProjectMigrationSQL(t, observer,
		"INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'sample', 'main', false)", id)
	return id
}

func testSprintFiveCreationStorage(t *testing.T, observer *pgx.Conn, at time.Time) {
	t.Helper()
	requireSprintFiveColumns(t, observer, "folder_operations", "requested_name", "expected_root", "deferred_outcome")
	const insert = `
INSERT INTO folder_operations (id, machine_id, request_key, command_id, kind, state, requested_name,
    expected_root, target_repository_id, reply, failure, retention_started_at, deferred_outcome)
VALUES ($1, $2, 'sample-request', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`
	type operation struct {
		kind, state                            string
		name, root, target, failure, retention any
		deferred                               any
		reply                                  []byte
	}
	args := func(t *testing.T, op operation) []any {
		return []any{projectMigrationID(t), projectMigrationID(t), projectMigrationID(t),
			op.kind, op.state, op.name, op.root, op.target, op.reply, op.failure, op.retention, op.deferred}
	}
	open := operation{kind: "create", state: "open", name: "sample", root: "/work"}
	deferred := open
	deferred.deferred = "expired"
	unknown := open
	unknown.state, unknown.failure, unknown.retention = "unknown", "unknown", at
	succeeded := open
	succeeded.state, succeeded.reply, succeeded.retention = "succeeded", []byte{1}, at
	failed := open
	failed.state, failed.failure, failed.retention = "failed", "not_taken", at
	for _, valid := range []operation{open, deferred, unknown, succeeded, failed} {
		execProjectMigrationSQL(t, observer, insert, args(t, valid)...)
	}

	repositoryID := seedSprintFiveRepository(t, observer)
	for _, tc := range []struct {
		name   string
		base   operation
		change func(*operation)
	}{
		{"MissingName", open, func(op *operation) { op.name = nil }},
		{"MissingRoot", open, func(op *operation) { op.root = nil }},
		{"TargetRepository", open, func(op *operation) { op.target = repositoryID }},
		{"OpenReply", open, func(op *operation) { op.reply = []byte{1} }},
		{"OpenFailure", open, func(op *operation) { op.failure = "not_taken" }},
		{"OpenRetention", open, func(op *operation) { op.retention = at }},
		{"UnknownWithoutRetention", unknown, func(op *operation) { op.retention = nil }},
		{"UnknownWithoutFailure", unknown, func(op *operation) { op.failure = nil }},
		{"UnknownWithAnotherFailure", unknown, func(op *operation) { op.failure = "not_taken" }},
		{"UnknownWithReply", unknown, func(op *operation) { op.reply = []byte{1} }},
		{"UnknownWithDeferredOutcome", unknown, func(op *operation) { op.deferred = "expired" }},
		{"SuccessWithoutReply", succeeded, func(op *operation) { op.reply = nil }},
		{"SuccessWithFailure", succeeded, func(op *operation) { op.failure = "not_taken" }},
		{"SuccessWithoutRetention", succeeded, func(op *operation) { op.retention = nil }},
		{"SuccessWithDeferredOutcome", succeeded, func(op *operation) { op.deferred = "expired" }},
		{"FailureWithoutReason", failed, func(op *operation) { op.failure = nil }},
		{"FailureWithReply", failed, func(op *operation) { op.reply = []byte{1} }},
		{"FailureWithoutRetention", failed, func(op *operation) { op.retention = nil }},
		{"FailureWithDeferredOutcome", failed, func(op *operation) { op.deferred = "expired" }},
		{"InspectWithName", operation{kind: "inspect", state: "open"}, func(op *operation) { op.name = "sample" }},
		{"InspectWithRoot", operation{kind: "inspect", state: "open"}, func(op *operation) { op.root = "/work" }},
		{"InspectWithDeferredOutcome", operation{kind: "inspect", state: "open"}, func(op *operation) { op.deferred = "expired" }},
		{"AddWithName", operation{kind: "add", state: "open"}, func(op *operation) { op.name = "sample" }},
		{"AddWithRoot", operation{kind: "add", state: "open"}, func(op *operation) { op.root = "/work" }},
		{"AddWithDeferredOutcome", operation{kind: "add", state: "open"}, func(op *operation) { op.deferred = "expired" }},
		{"UnknownInspection", unknown, func(op *operation) { op.kind, op.name, op.root = "inspect", nil, nil }},
		{"UnknownAdd", unknown, func(op *operation) { op.kind, op.name, op.root = "add", nil, nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change(&tc.base)
			rejectProjectMigrationSQL(t, observer, "23514", insert, args(t, tc.base)...)
		})
	}
}

func testSprintFiveIndexes(t *testing.T, observer *pgx.Conn) {
	t.Helper()
	requireSprintFiveColumns(t, observer, "repository_folders", "held_by_agent_id")
	if !storetest.Scalar[bool](t, observer, `
SELECT EXISTS (
    SELECT FROM pg_index i
    WHERE i.indrelid = to_regclass('repository_folders') AND i.indisvalid AND i.indisunique
      AND i.indpred IS NOT NULL AND i.indnkeyatts = 1
      AND pg_get_indexdef(i.indexrelid, 1, true) = 'held_by_agent_id'
)`) {
		t.Error("The checkout holder needs a unique partial index.")
	}
	// The holder index covers every set holder, with or without a saved first commit (issue 1727).
	holderRows := storetest.Scalar[[]string](t, observer, `
SELECT ARRAY(
    SELECT pg_get_expr(i.indpred, i.indrelid) FROM pg_index i
    WHERE i.indrelid = to_regclass('repository_folders') AND i.indisvalid AND i.indisunique
      AND i.indpred IS NOT NULL AND pg_get_indexdef(i.indexrelid, 1, true) = 'held_by_agent_id'
)`)
	if len(holderRows) != 1 {
		t.Fatal("The checkout holder needs exactly one unique partial index.")
	}
	if covered := storetest.Scalar[[]string](t, observer, `
SELECT ARRAY(
    SELECT label FROM (VALUES
        ('held'::text, 'agent'::text, NULL::text), ('held with commit', 'agent', 'commit'),
        ('free', NULL, NULL), ('free with commit', NULL, 'commit')
    ) AS repository_folders(label, held_by_agent_id, first_commit)
    WHERE (`+holderRows[0]+`) ORDER BY label
)`); !slices.Equal(covered, []string{"held", "held with commit"}) {
		t.Error("The checkout holder index must cover every set holder, with or without a saved first commit.")
	}
	if !storetest.Scalar[bool](t, observer, `
SELECT EXISTS (
    SELECT FROM pg_index i
    WHERE i.indrelid = to_regclass('repository_folders') AND i.indisvalid AND i.indpred IS NULL
      AND i.indnkeyatts >= 3
      AND pg_get_indexdef(i.indexrelid, 1, true) = 'machine_id'
      AND pg_get_indexdef(i.indexrelid, 2, true) = 'repository_id'
      AND i.indkey[2] = (
          SELECT attnum FROM pg_attribute WHERE attrelid = i.indrelid AND attname = 'id'
      )
      AND i.indcollation[2] = 'pg_catalog."C"'::regcollation AND (i.indoption[2] & 1) = 0
)`) {
		t.Error("The checkout selection index must order folder identifiers by ascending bytes after machine and repository.")
	}
	if !storetest.Scalar[bool](t, observer, `
SELECT EXISTS (
    SELECT FROM pg_index i
    WHERE i.indrelid = to_regclass('projects') AND i.indisvalid AND i.indpred IS NULL
      AND pg_get_indexdef(i.indexrelid, 1, true) = 'repository_id'
)`) {
		t.Error("The projects table needs an index starting with repository_id for the orphan check.")
	}
	predicates := storetest.Scalar[[]string](t, observer, `
SELECT ARRAY(
    SELECT pg_get_expr(i.indpred, i.indrelid) FROM pg_index i
    WHERE i.indrelid = to_regclass('folder_operations') AND i.indisvalid AND i.indpred IS NOT NULL
      AND pg_get_indexdef(i.indexrelid, 1, true) = 'machine_id'
)`)
	for _, predicate := range predicates {
		// Evaluate the migration-owned predicate on every operation state.
		states := storetest.Scalar[[]string](t, observer, `
SELECT ARRAY(
    SELECT state FROM (VALUES ('open'::text), ('unknown'), ('succeeded'), ('failed')) AS folder_operations(state)
    WHERE (`+predicate+`) ORDER BY state
)`)
		if slices.Equal(states, []string{"open", "unknown"}) {
			return
		}
	}
	t.Error("The machine removal index must cover open and unknown operations.")
}

func testSprintFiveAttachmentEvidence(t *testing.T) {
	f := newReportFixture(t, reportControls{})
	streamID := repositoryStreamID(t, f, f.machine)
	mark := uint64(0)
	origin := repositoryOrigin{remote: new("https://example.test/sample.git"), first: new("first-observation")}
	_, first := applyRepositoryAdd(t, f, f.machine, streamID, &mark, nil, "/work/sample", origin)
	folders := []*webv1.RepositoryFolder{first.GetFolder()}
	projection := first.GetRepository()
	target := new(projection.GetId())
	requireRepositoryMetadata(t, projection, &webv1.Repository{
		Id: *target, Name: "sample", MainBranch: "main", Letters: "SA", Remote: origin.remote, FirstCommit: origin.firstCommit(),
	})

	// A second checkout of the same history and one without a commit join the repository under the
	// rule of identity (issue 2033).
	for _, tc := range []struct {
		path   string
		commit *string
	}{
		{"/work/other", origin.first},
		{"/work/unborn", nil},
	} {
		_, added := applyRepositoryAdd(t, f, f.machine, streamID, &mark, target, tc.path,
			repositoryOrigin{remote: origin.remote, first: tc.commit})
		requireRepositoryFolder(t, added.GetFolder(), f.machine, tc.path)
		folders = append(folders, added.GetFolder())
		projection = added.GetRepository()
	}
	// The saved path is added again with its own first commit, and the folder that had no commit when
	// it was attached takes the first commit of the later report (issue 2033). The repository's set
	// is the union of its folders' sets, so it gains the later root (review 2 of issue 2033).
	for _, again := range []struct {
		folder *webv1.RepositoryFolder
		first  *string
	}{{first.GetFolder(), origin.first}, {folders[2], new("later-observation")}} {
		folder := again.folder
		_, reused := applyRepositoryAdd(t, f, f.machine, streamID, &mark, target, folder.GetResolvedPath(),
			repositoryOrigin{remote: origin.remote, first: again.first})
		if !proto.Equal(reused.GetFolder(), folder) || reused.GetRepository().GetId() != projection.GetId() {
			t.Fatal("Attaching the saved path again changed its folder identity or repository.")
		}
		projection = reused.GetRepository()
	}
	union := slices.Sorted(slices.Values([]string{rootOf("first-observation"), rootOf("later-observation")}))
	if got := repositoryObserve[[]string](t, f, "SELECT root_commits FROM repositories WHERE id = $1", *target); !slices.Equal(got, union) ||
		projection.GetFirstCommit() != union[0] {
		t.Fatalf("The repository holds the roots %v and shows the first commit %q, want %v.", got, projection.GetFirstCommit(), union)
	}
	requireRepositoryProjection(t, f, projection, folders...)
	baseline := proto.CloneOf(first.GetRepository())
	baseline.Folders, baseline.FirstCommit = nil, new(union[0])
	requireRepositoryMetadata(t, projection, baseline)

	requireSprintFiveColumns(t, f.observer, "repository_folders", "first_commit")
	for i, want := range []*string{origin.first, origin.first, new("later-observation")} {
		if !repositoryObserve[bool](t, f,
			"SELECT first_commit IS NOT DISTINCT FROM $2::text FROM repository_folders WHERE id = $1", folders[i].GetId(),
			repositoryOrigin{first: want}.firstCommit()) {
			t.Errorf("Checkout %d did not retain its own optional first-commit evidence.", i+1)
		}
	}
}
