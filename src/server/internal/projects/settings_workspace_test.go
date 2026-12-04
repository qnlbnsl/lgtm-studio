package projects_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestWorkspaceSettingRoutesRepositoryOperations(t *testing.T) {
	f := newSetupFixture(t)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), requests.Migrations(), settings.Migrations()); err != nil {
		t.Fatal(err)
	}
	service := settings.NewService(f.db, nil, nil, t.Context(), settings.Options{})
	const workspace = "/workspace/saved"
	saved := runProjectCall(t.Context(), service.SetServiceSettings, &webv1.SetServiceSettingsRequest{
		BaseRevision: 1, Settings: &webv1.ServiceSettings{WorkspaceFolder: workspace},
	}, projectMigrationID(t))
	if saved.err != nil {
		t.Fatalf("The workspace could not be saved: %v", saved.err)
	}

	repo := f.track(t, setupLink, projectMigrationID(t))
	result := f.setUp(t, repo.GetId(), projectMigrationID(t))
	if result.err != nil {
		t.Fatalf("The set-up was refused: %v", result.err)
	}
	_, _, clone := f.clone(t, repo.GetId())
	if clone.GetExpectedRoot() != workspace || !clone.GetUseWorkspace() {
		t.Errorf("The clone targets %q, want the saved workspace.", clone.GetExpectedRoot())
	}

	call := createRepositoryCall{key: projectMigrationID(t), machine: f.machine, name: "new-repo"}
	task := call.start(t, t.Context(), f.service)
	var admission createRepositoryAdmission
	storetest.Poll(t, "the creation operation to be admitted", func() bool {
		select {
		case <-task.Done():
			t.Fatalf("Creation was refused: %v", task.Result().err)
		default:
		}
		err := f.observer.QueryRow(t.Context(), "SELECT id, command_id FROM folder_operations WHERE request_key = $1", call.key).
			Scan(&admission.operationID, &admission.commandID)
		return err == nil
	})
	data := storetest.Scalar[[]byte](t, f.observer, "SELECT payload FROM link_commands WHERE id = $1", admission.commandID)
	var command linkv1.Command
	if err := proto.Unmarshal(data, &command); err != nil || command.GetMakeRepository().GetExpectedRoot() != workspace || !command.GetMakeRepository().GetUseWorkspace() {
		t.Errorf("The creation command does not name the saved workspace: %v, %v.", command.GetMakeRepository(), err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
			return err
		}
		return f.service.ApplyRepositoryMade(ctx, tx, f.machine, &linkv1.RepositoryMade{
			OperationId: admission.operationID, CommandId: admission.commandID,
			Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
				ResolvedPath: workspace + "/" + call.name, Name: call.name, MainBranch: "main",
				CheckedOutBranch: proto.String("main"), Clean: true,
			}},
		})
	}); err != nil {
		t.Fatal(err)
	}
	created := task.Wait(t)
	reply, _ := created.reply.(*webv1.CreateRepositoryResponse)
	if created.err != nil || reply.GetFolder().GetResolvedPath() != workspace+"/"+call.name {
		t.Fatalf("Creation did not accept the report from the saved workspace: %v, %v.", reply, created.err)
	}
}
