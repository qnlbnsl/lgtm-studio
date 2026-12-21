package workflow_test

import (
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestSavedWorkflowFolderTakesEffect(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_folder_setting")
	serviceScope := webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE
	repoScope := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	writeFile(t, filepath.Join(f.folder, workflow.OverrideFile), overrideFile(t, "Initial loop", "plan"))
	next := t.TempDir()
	writeFile(t, filepath.Join(next, workflow.OverrideFile), overrideFile(t, "Chosen loop", "plan"))
	list := func() *webv1.ListWorkflowsResponse {
		t.Helper()
		result, err := f.workflows.ListWorkflows(t.Context(), connect.NewRequest(&webv1.ListWorkflowsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return result.Msg
	}

	if got := list().GetFolder(); got != f.folder || f.effective(t, "p1").Workflow.GetName() != "Initial loop" {
		t.Fatalf("The initial workflow folder is %q, want the startup value.", got)
	}
	if _, err := f.save(t, repoScope, repoOne, 0, named("Repository loop")); err != nil {
		t.Fatal(err)
	}
	change := &webv1.SetWorkflowFolderRequest{Folder: next, BaseFolder: f.folder}
	request := keyed(f, change)
	for range 2 {
		saved, err := f.workflows.SetWorkflowFolder(t.Context(), request)
		if err != nil || saved.Msg.GetFolder() != next {
			t.Fatalf("Saving or replaying the chosen folder returned %v, %v.", saved, err)
		}
	}
	if got := f.effective(t, "p3").Workflow.GetName(); got != "Chosen loop" {
		t.Fatalf("The project uses %q immediately after the save, want Chosen loop.", got)
	}
	if got := f.effective(t, "p1").Workflow.GetName(); got != "Repository loop" {
		t.Fatalf("The repository's project uses %q, want its repository override.", got)
	}
	if got := list().GetFolder(); got != next {
		t.Fatalf("The workflow list returned folder %q, want the saved folder.", got)
	}

	wrong := &webv1.SetWorkflowFolderRequest{Folder: filepath.Join(next, workflow.OverrideFile), BaseFolder: next}
	if _, err := f.workflows.SetWorkflowFolder(t.Context(), keyed(f, wrong)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A file was accepted as the folder: %v.", err)
	}
	if _, err := f.workflows.SetWorkflowFolder(t.Context(), keyed(f, change)); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A save from the original folder returned %v, want aborted.", err)
	}
	update := &webv1.SaveWorkflowRequest{Scope: serviceScope, Folder: proto.String(f.folder), BaseVersion: 1, Workflow: named("Updated in settings")}
	if _, err := f.workflows.SaveWorkflow(t.Context(), keyed(f, update)); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A workflow edit from the original folder returned %v, want aborted.", err)
	}
	update.Folder = proto.String(next)
	if _, err := f.workflows.SaveWorkflow(t.Context(), keyed(f, update)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(next, workflow.VersionFile(2))); err != nil {
		t.Fatalf("The chosen folder did not receive the saved version: %v.", err)
	}

	f.service = workflow.NewService(f.db, workflow.New(f.folder, nil))
	f.workflows = workflow.NewWorkflows(f.service, f.machine, machinecalls.NewReceipts(f.db))
	if got := f.effective(t, "p3").Workflow.GetName(); got != "Updated in settings" {
		t.Fatalf("After server restart the project uses %q, want the file in the chosen folder.", got)
	}
	if _, err := f.workflows.SetWorkflowFolder(t.Context(), keyed(f, &webv1.SetWorkflowFolderRequest{Folder: f.folder, BaseFolder: next})); err != nil {
		t.Fatal(err)
	}
	old, err := f.definition(t, serviceScope, "", nil)
	if err != nil || old.GetVersion() != 1 || old.GetWorkflow().GetName() != "Initial loop" {
		t.Fatalf("The original folder lost its workflow history: %v, %v.", old, err)
	}
}
