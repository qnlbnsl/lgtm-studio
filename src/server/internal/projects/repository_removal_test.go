package projects_test

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The removal of a repository, issue 1537, as the owner decided it on 2026-12-04. An archived or a
// deleted project does not keep a repository. The removal stops and retires the repository's own
// agent in the same write. A preview, a terminal, an action run or a test run that has not ended
// refuses it. The server forgets the repository and sends nothing about its checkouts.

const (
	removalRestoreRefused = "The repository of the project was removed."
	removalPreviewRuns    = "A preview of the repository has not stopped."
	removalTerminalOpen   = "A terminal of the repository has not ended."
	removalActionRunOpen  = "An action run of the repository has not ended."
	removalTestRunOpen    = "A test run of the repository has not ended."
)

func (f *setupFixture) untrack(t *testing.T, id, key string) operationResult {
	t.Helper()
	return runProjectCall(t.Context(), f.service.UntrackRepository, &webv1.UntrackRepositoryRequest{RepositoryId: id}, key)
}

// seedRemovalProject stores a work project of the repository on the fixture's machine.
func (f *setupFixture) seedRemovalProject(t *testing.T, repository string, archived, deleted bool) string {
	t.Helper()
	id := projectMigrationID(t)
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target, archived, deleted)
VALUES ($1, $2, $3, $4, $5, 'Sample work', 'Sample goal', 'work', 'lgtm/sample-' || left($1, 8), 'main', $6, $7)`,
		id, repository, projectMigrationID(t), f.machine, projectMigrationID(t), archived, deleted)
	return id
}

// requireForgotten checks that the repository left the list and the watch, with its folder records.
func (f *setupFixture) requireForgotten(t *testing.T, repository string) {
	t.Helper()
	if f.repository(t, repository) != nil {
		t.Error("A removed repository must leave the list of repositories.")
	}
	if observeCreateProject[string](t, f.createProjectFixture,
		"SELECT change FROM feed WHERE topic = 'repositories' AND key = $1 ORDER BY position DESC LIMIT 1", repository) != "removed" {
		t.Error("The removal must publish the removed repository on the repositories watch.")
	}
	if observeCreateProject[bool](t, f.createProjectFixture,
		"SELECT EXISTS (SELECT FROM repository_folders WHERE repository_id = $1)", repository) {
		t.Error("The removal must delete the records of the repository's folders.")
	}
}

func (f *setupFixture) listedProjects(t *testing.T) []*webv1.Project {
	t.Helper()
	var listed []*webv1.Project
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		listed, err = projects.ListProjectsForTest(ctx, tx)
		return err
	}); err != nil {
		t.Fatalf("The projects watch could not read its snapshot: %v", err)
	}
	return listed
}

// Point 1. A project that is neither archived nor deleted keeps its repository. An archived and a
// deleted project do not. The archived project stays readable, and it cannot be restored.
func TestUntrackRepositoryIgnoresArchivedAndDeletedProjects(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	const link = "https://example.test/owner/notes.git"
	repository := f.track(t, link, "track-notes").GetId()
	f.addFolder(t, f.machine, repository, "/work/notes", nil)
	work := f.seedRemovalProject(t, repository, false, false)
	f.seedRemovalProject(t, repository, true, true)

	requireOperationRefusal(t, f.untrack(t, repository, "untrack-active"), connect.CodeFailedPrecondition, trackHasProject)
	if f.repository(t, repository) == nil {
		t.Fatal("A refused removal must leave the repository in the list.")
	}

	execProjectMigrationSQL(t, f.observer, "UPDATE projects SET archived = true WHERE id = $1", work)
	if result := f.untrack(t, repository, "untrack-archived"); result.err != nil {
		t.Fatalf("A repository whose only projects are archived or deleted must be removed, got %v.", result.err)
	}
	f.requireForgotten(t, repository)

	// The archived project stays in the projects watch, and still names its repository.
	if !slices.ContainsFunc(f.listedProjects(t), func(project *webv1.Project) bool {
		return project.GetId() == work && project.GetRepositoryId() == repository && project.GetArchived() &&
			project.GetRemovedRepositoryName() == "notes"
	}) {
		t.Error("The archived project must keep its removed repository's identifier and name.")
	}
	requireOperationRefusal(t, runProjectCall(t.Context(), f.service.RestoreProject,
		&webv1.RestoreProjectRequest{ProjectId: work}, "restore-removed"), connect.CodeFailedPrecondition, removalRestoreRefused)

	// The server forgot the repository: its identifier is unknown, and its link is a new repository.
	requireOperationRefusal(t, f.untrack(t, repository, "untrack-again"), connect.CodeNotFound, createNoRepository)
	requireOperationRefusal(t, f.setUp(t, repository, "setup-removed"), connect.CodeNotFound, createNoRepository)
	requireOperationRefusal(t, runCreateProject(t.Context(), f.service, createProjectRequest(f.machine, repository), "create-removed"),
		connect.CodeNotFound, createNoRepository)
	if again := f.track(t, link, "track-notes-again"); again.GetId() == repository || len(again.GetFolders()) != 0 {
		t.Error("The link of a removed repository must be tracked as a new repository without a folder.")
	}
}

func TestUntrackRepositoryRefreshesArchivedWorkProjects(t *testing.T) {
	f := newSetupFixture(t)
	repo := f.track(t, setupLink, "track-tool")
	work := f.seedRemovalProject(t, repo.GetId(), true, false)
	if slices.ContainsFunc(f.listedProjects(t), func(p *webv1.Project) bool {
		return p.GetId() == work && p.RemovedRepositoryName != nil
	}) {
		t.Fatal("A project must omit the removed name while the repository is present.")
	}
	before := observeCreateProject[int64](t, f.createProjectFixture, "SELECT coalesce(max(position), 0) FROM feed")
	if result := f.untrack(t, repo.GetId(), "remove-tool"); result.err != nil {
		t.Fatal(result.err)
	}
	if !observeCreateProject[bool](t, f.createProjectFixture, `
SELECT EXISTS (SELECT FROM feed WHERE position > $1 AND topic = 'projects' AND key = 'refresh' AND change = 'saved')`, before) {
		t.Error("An open projects watch must refresh when the repository disappears.")
	}
	if !slices.ContainsFunc(f.listedProjects(t), func(p *webv1.Project) bool {
		return p.GetId() == work && p.GetArchived() && p.GetRemovedRepositoryName() == repo.GetName()
	}) {
		t.Error("The refreshed project must name the removed tracked repository.")
	}
}

// Point 2. The removal stops the agents of the repository's own project and archives that project
// in the same write. A refused removal stops nothing.
func TestUntrackRepositoryStopsAndRetiresItsAgent(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := f.track(t, setupLink, "track-tool").GetId()
	f.setUp(t, repository, "setup-tool")
	operation, command, _ := f.clone(t, repository)
	f.apply(t, clonedFacts(operation, command))
	own := observeCreateProject[string](t, f.createProjectFixture,
		"SELECT id FROM projects WHERE repository_id = $1 AND kind = 'repository' AND NOT archived", repository)
	stops := func() int {
		return observeCreateProject[int](t, f.createProjectFixture, "SELECT count(*) FROM project_test_stops WHERE project_id = $1", own)
	}

	work := f.seedRemovalProject(t, repository, false, false)
	requireOperationRefusal(t, f.untrack(t, repository, "untrack-with-work"), connect.CodeFailedPrecondition, trackHasProject)
	if stops() != 0 || observeCreateProject[bool](t, f.createProjectFixture, "SELECT archived FROM projects WHERE id = $1", own) {
		t.Fatal("A refused removal must leave the repository's agent running and its project active.")
	}

	execProjectMigrationSQL(t, f.observer, "UPDATE projects SET archived = true WHERE id = $1", work)
	if result := f.untrack(t, repository, "untrack-set-up"); result.err != nil {
		t.Fatalf("A set-up repository whose only project is its own must be removed, got %v.", result.err)
	}
	if stops() != 1 {
		t.Errorf("The removal stopped the agents of the repository's own project %d times, want once.", stops())
	}
	if !observeCreateProject[bool](t, f.createProjectFixture, "SELECT archived AND NOT deleted FROM projects WHERE id = $1", own) {
		t.Error("The removal must archive the repository's own project, so that its agent is never resumed.")
	}
	if observeCreateProject[string](t, f.createProjectFixture,
		"SELECT change FROM feed WHERE topic = 'projects' AND key = $1 ORDER BY position DESC LIMIT 1", own) != "saved" {
		t.Error("The removal must publish the archived project on the projects watch.")
	}
	f.requireForgotten(t, repository)
	if slices.ContainsFunc(f.listedProjects(t), func(p *webv1.Project) bool {
		return p.GetId() == own && p.RemovedRepositoryName != nil
	}) {
		t.Error("The retired repository agent must not appear as an archived work project.")
	}
}

// Point 3. A preview, a terminal, an action run or a test run of the repository, or of one of its
// projects, that has not ended refuses the removal with a statement that names it.
func TestUntrackRepositoryRefusedWhileSomethingRuns(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := f.track(t, "https://example.test/owner/busy.git", "track-busy").GetId()
	f.addFolder(t, f.machine, repository, "/work/busy", nil)
	archived := f.seedRemovalProject(t, repository, true, false)
	exec := func(sql string, args ...any) {
		t.Helper()
		execProjectMigrationSQL(t, f.observer, sql, args...)
	}
	refused := func(key, sentence string) {
		t.Helper()
		requireOperationRefusal(t, f.untrack(t, repository, key), connect.CodeFailedPrecondition, sentence)
		if f.repository(t, repository) == nil {
			t.Fatalf("The removal refused with %q must leave the repository in the list.", sentence)
		}
	}
	const preview = `
INSERT INTO previews (id, project_id, repository_id, name, command, port, machine_id, state)
VALUES ($1, $2, $3, 'web', 'pnpm dev', 5173, $4, $5)`
	const terminal = `
INSERT INTO terminals (id, name, place_kind, place_id, checkout_kind, checkout_id, machine_id, folder_label, state, opened_at, agent_id)
VALUES ($1, 'shell', $2, $3, $4, $5, $6, 'busy', $7, transaction_timestamp(), $5)`

	t.Run("Preview", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		id := projectMigrationID(t)
		exec(preview, id, nil, repository, f.machine, "running")
		refused("untrack-preview", removalPreviewRuns)
		exec("UPDATE previews SET state = 'starting', repository_id = NULL, project_id = $2 WHERE id = $1", id, archived)
		refused("untrack-project-preview", removalPreviewRuns)
		exec("UPDATE previews SET state = 'failed' WHERE id = $1", id)
	})
	t.Run("Terminal", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		id := projectMigrationID(t)
		exec(terminal, id, "repository", repository, nil, nil, f.machine, "open")
		refused("untrack-terminal", removalTerminalOpen)
		exec("UPDATE terminals SET state = 'closing', place_kind = 'project', place_id = $2 WHERE id = $1", id, archived)
		refused("untrack-project-terminal", removalTerminalOpen)
		exec("UPDATE terminals SET state = 'ended', ended_at = transaction_timestamp() WHERE id = $1", id)
		// The terminal of an interactive agent ends with its agent, which the removal stops.
		exec(terminal, projectMigrationID(t), "repository", repository, "agent", projectMigrationID(t), f.machine, "open")
	})
	t.Run("ActionRun", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		id := projectMigrationID(t)
		exec(`
INSERT INTO action_runs (id, repository_id, path, name, commit, branch, machine_id, checkout_path, starter, state)
VALUES ($1, $2, '.github/workflows/check.yml', 'Check', repeat('a', 40), 'main', $3, '/work/busy', 'owner', 1)`,
			id, repository, f.machine)
		refused("untrack-action-queued", removalActionRunOpen)
		exec("UPDATE action_runs SET state = 2, started_at = clock_timestamp() WHERE id = $1", id)
		refused("untrack-action-running", removalActionRunOpen)
		exec("UPDATE action_runs SET state = 3, ended_at = clock_timestamp() WHERE id = $1", id)
	})
	t.Run("TestRun", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		id := projectMigrationID(t)
		exec(`
INSERT INTO test_runs (id, repository_id, class, scope, tree_id, with_changes, source_bytes, source_sha256,
    definition, definition_sha256, definition_differs, state)
VALUES ($1, $2, 'check', 1, 'tree', false, 0, decode(repeat('00', 32), 'hex'), '', decode(repeat('00', 32), 'hex'), false, 'queued')`,
			id, repository)
		refused("untrack-test-queued", removalTestRunOpen)
		exec("UPDATE test_runs SET state = 'running', started_at = clock_timestamp() WHERE id = $1", id)
		refused("untrack-test-running", removalTestRunOpen)
		exec("UPDATE test_runs SET state = 'passed', finished_at = clock_timestamp() WHERE id = $1", id)
	})

	if result := f.untrack(t, repository, "untrack-ended"); result.err != nil {
		t.Fatalf("A repository whose previews, terminals and runs have ended must be removed, got %v.", result.err)
	}
	f.requireForgotten(t, repository)
}

// Point 4. The removal of a repository with checkouts deletes the records of its folders and
// stores no command for a machine, so no file on a machine is deleted.
func TestUntrackRepositorySendsNothingToItsMachines(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := f.track(t, "https://example.test/owner/kept.git", "track-kept").GetId()
	f.addFolder(t, f.machine, repository, "/work/kept", nil)
	f.addFolder(t, f.machine, repository, "/work/kept-second", nil)
	commands := func() int {
		return observeCreateProject[int](t, f.createProjectFixture,
			"SELECT (SELECT count(*) FROM link_commands) + (SELECT count(*) FROM project_test_clones)")
	}
	before := commands()

	if result := f.untrack(t, repository, "untrack-kept"); result.err != nil {
		t.Fatalf("A repository with checkouts and no project must be removed, got %v.", result.err)
	}
	f.requireForgotten(t, repository)
	if observeCreateProject[bool](t, f.createProjectFixture, "SELECT EXISTS (SELECT FROM repositories WHERE id = $1)", repository) {
		t.Error("A removed repository that no project names must leave no row.")
	}
	if after := commands(); after != before {
		t.Errorf("The removal stored %d commands for the machines, want none: the checkouts stay on their disks.", after-before)
	}
	if result := f.untrack(t, repository, "untrack-kept"); result.err != nil {
		t.Errorf("A replayed removal must return its receipt, got %v.", result.err)
	}
}
