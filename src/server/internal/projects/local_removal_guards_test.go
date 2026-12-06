package projects_test

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestRemoveLocalRepositoryWaitsForOpenMerges(t *testing.T) {
	f := newSetupFixture(t)
	if err := f.db.Migrate(t.Context(), setupParts(agents.Migrations())...); err != nil {
		t.Fatal(err)
	}
	repository := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repository, "/work/local", nil)
	project := f.seedRemovalProject(t, repository, false, false)
	execProjectMigrationSQL(t, f.observer, "UPDATE projects SET folder_id = $2 WHERE id = $1", project, folder.id)
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_merges (project_id, state, target, approved, requested_at, machine_id, operation_id, command_id)
VALUES ($1, 'merging', 'main', true, now(), $2, $3, $4)`, project, f.machine, projectMigrationID(t), projectMigrationID(t))

	const refusal = "A merge of the project has not ended."
	requireOperationRefusal(t, f.untrack(t, repository, "remove-during-merge"), connect.CodeFailedPrecondition, refusal)
	if kept := f.repository(t, repository); kept == nil || len(kept.GetFolders()) != 1 {
		t.Fatal("A refused removal must leave the repository and its folder in the list.")
	}
	if !observeCreateProject[bool](t, f.createProjectFixture, `
SELECT NOT archived AND folder_id = $2 FROM projects WHERE id = $1`, project, folder.id) {
		t.Fatal("A refused removal must leave the project active and attached.")
	}
	execProjectMigrationSQL(t, f.observer, "UPDATE project_merges SET state = 'merged', merged_at = now() WHERE project_id = $1", project)
	if result := f.untrack(t, repository, "remove-after-merge"); result.err != nil {
		t.Fatalf("Removal refused after the merge ended: %v.", result.err)
	}
	f.requireForgotten(t, repository)
}

func TestRemoveLocalRepositoryAfterItsLastMachine(t *testing.T) {
	f := newSetupFixture(t)
	if err := f.db.Migrate(t.Context(), setupParts(agents.Migrations())...); err != nil {
		t.Fatal(err)
	}
	repository := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repository, "/work/local", nil)
	project := f.seedRemovalProject(t, repository, false, false)
	execProjectMigrationSQL(t, f.observer, "UPDATE projects SET folder_id = $2 WHERE id = $1", project, folder.id)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.Delete(ctx, tx, f.machine); err != nil {
			return err
		}
		return f.service.RemoveMachine(ctx, tx, f.machine)
	}); err != nil {
		t.Fatal(err)
	}
	if kept := f.repository(t, repository); kept == nil || kept.GetTracked() || len(kept.GetFolders()) != 0 {
		t.Fatal("After machine removal, the local repository must stay in the list without folders.")
	}

	if result := f.untrack(t, repository, "remove-without-folders"); result.err != nil {
		t.Fatalf("Removal refused after the last machine was removed: %v.", result.err)
	}
	f.requireForgotten(t, repository)
	if !slices.ContainsFunc(f.listedProjects(t), func(p *webv1.Project) bool {
		return p.GetId() == project && p.GetRepositoryId() == repository && p.GetFolderId() == "" &&
			p.GetArchived() && p.GetRemovedRepositoryName() == "sample"
	}) {
		t.Error("The project must stay in the list, archived and detached, with the former repository name.")
	}
}
