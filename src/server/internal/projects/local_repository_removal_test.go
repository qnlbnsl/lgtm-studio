package projects_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestRemoveLocalRepositoryPreservesProjectHistory(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repository, "/work/local", nil)
	f.addFolder(t, f.machine, repository, "/work/local-two", nil)
	work := f.seedRemovalProject(t, repository, false, false)
	start := projectMigrationID(t)
	execProjectMigrationSQL(t, f.observer, `UPDATE projects SET folder_id = $2 WHERE id = $1`, work, folder.id)
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state,
    start_id, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision, checkout_folder_id)
SELECT lead_agent_id, id, machine_id, 'Project lead', 'claude', 4, 'idle', $2, 1, true, 1, 1, 1, folder_id
FROM projects WHERE id = $1`, work, start)
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, start_id)
SELECT lead_agent_id, 1, 1, now(), 1, 'user', 'A record of the work.', $2 FROM projects WHERE id = $1`, work, start)
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO folder_holds (start_id, folder_id, agent_id)
SELECT $2, folder_id, lead_agent_id FROM projects WHERE id = $1`, work, start)

	stops := func() int {
		return observeCreateProject[int](t, f.createProjectFixture, `SELECT count(*) FROM project_test_stops WHERE project_id = $1`, work)
	}
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_merges (project_id, state, target, requested_at) VALUES ($1, 'waiting', 'main', now())`, work)
	requireOperationRefusal(t, f.untrack(t, repository, "remove-local-merging"), connect.CodeFailedPrecondition, "A merge of the project has not ended.")
	if current := f.repository(t, repository); len(current.GetFolders()) != 2 || stops() != 0 {
		t.Fatal("A refused removal must keep both attachments and stop no agent.")
	}
	execProjectMigrationSQL(t, f.observer, `DELETE FROM project_merges WHERE project_id = $1`, work)
	execProjectMigrationSQL(t, f.observer, `INSERT INTO project_pauses (project_id, team_id, paused_at) VALUES ($1, '', now())`, work)

	if result := f.untrack(t, repository, "remove-local-idle"); result.err != nil {
		t.Fatalf("The local repository with a waiting agent could not be removed: %v.", result.err)
	}
	if stops() != 1 {
		t.Error("The removal must stop the agents of the project.")
	}
	if observeCreateProject[bool](t, f.createProjectFixture, `SELECT EXISTS (SELECT FROM project_pauses WHERE project_id = $1)`, work) {
		t.Error("The removal must end the pause of the project.")
	}
	f.requireForgotten(t, repository)
	if !slices.ContainsFunc(f.listedProjects(t), func(project *webv1.Project) bool {
		return project.GetId() == work && project.GetRepositoryId() == repository && project.GetFolderId() == "" &&
			project.GetRunnerId() == f.machine && project.GetName() == "Sample work" && project.GetArchived() &&
			project.GetRemovedRepositoryName() == "sample"
	}) {
		t.Error("The work project must keep its identity and machine, and be archived without an attached folder.")
	}
	if !observeCreateProject[bool](t, f.createProjectFixture, `
SELECT checkout_folder_id IS NULL AND NOT EXISTS (SELECT FROM folder_holds WHERE agent_id = agents.id)
FROM agents WHERE project_id = $1`, work) {
		t.Error("The detached folder must leave no agent checkout reference or hold.")
	}
	if got := observeCreateProject[string](t, f.createProjectFixture, `
SELECT i.text FROM thread_items i JOIN projects p ON p.lead_agent_id = i.agent_id WHERE p.id = $1`, work); got != "A record of the work." {
		t.Error("The archived project must keep the lead's conversation.")
	}
	requireOperationRefusal(t, runProjectCall(t.Context(), f.service.RestoreProject,
		&webv1.RestoreProjectRequest{ProjectId: work}, "restore-removed-local"), connect.CodeFailedPrecondition, removalRestoreRefused)
}
