package workflow_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A sprint keeps the copy of the effective workflow of the moment it was planned: a later change
// of the file reaches the next sprint, and the kept copy stays. GetWorkflow answers with the
// project's effective workflow, its file, its SHA-256 and the problems of the overrides.
func TestKeptCopyAndGetWorkflow(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "workflow_copies"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	write := func(what string, run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), run); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// The projects table of the Projects part stands in with the two columns that are read.
	const repo = "0193a6b2-7c41-7d2e-9f00-0123456789ab"
	write("The projects table could not be made", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, import_request_id text);
INSERT INTO projects VALUES ('project-1', '`+repo+`'), ('project-2', 'another-repository')`)
		return err
	})
	if err := db.Migrate(t.Context(), workflow.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}

	folder := t.TempDir()
	repoFile, _ := workflow.RepositoryFile(repo)
	writeFile(t, filepath.Join(folder, repoFile), overrideFile(t, "Repository loop", "plan"))
	service := workflow.NewService(db, workflow.New(folder, nil))

	keep := func(e workflow.Effective) []byte {
		t.Helper()
		var sum []byte
		write("The copy could not be kept", func(ctx context.Context, tx *store.Tx) error {
			var err error
			sum, err = workflow.Keep(ctx, tx, e)
			return err
		})
		return sum
	}
	kept := func(sum []byte) (*webv1.Workflow, error) {
		t.Helper()
		var w *webv1.Workflow
		var keptErr error
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			w, keptErr = workflow.Kept(ctx, tx, sum)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return w, keptErr
	}

	var first workflow.Effective
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		first, err = service.ForProject(ctx, tx, "project-1")
		return err
	}); err != nil || first.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY {
		t.Fatalf("The project's workflow came from %v (%v), want its repository's file.", first.Source, err)
	}
	sum := keep(first)
	if string(sum) != string(first.SHA256[:]) || string(keep(first)) != string(sum) {
		t.Fatal("Keeping a copy did not return its SHA-256, or keeping it again changed it.")
	}

	// The owner changes the file. The next sprint gets the new copy, and the kept copy stays.
	writeFile(t, filepath.Join(folder, repoFile), overrideFile(t, "Repository loop 2", "build"))
	answer, err := service.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: "project-1"}))
	if err != nil {
		t.Fatal(err)
	}
	got := answer.Msg
	if got.GetSource() != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY || got.GetFile() != repoFile ||
		got.GetWorkflow().GetName() != "Repository loop 2" || string(got.GetSha256()) == string(sum) || len(got.GetProblems()) != 0 {
		t.Fatalf("GetWorkflow answered %v.", got)
	}
	old, err := kept(sum)
	if err != nil || !proto.Equal(old, first.Workflow) || workflow.FirstPhase(old, webv1.PhaseScope_PHASE_SCOPE_SPRINT).GetId() != "plan" {
		t.Fatalf("The kept copy changed with the file (%v).", err)
	}
	if _, err := kept(make([]byte, 32)); !errors.Is(err, workflow.ErrNoCopy) {
		t.Fatalf("An unknown copy gave %v, want ErrNoCopy.", err)
	}

	// Another repository's project uses the shipped workflow; a copy of it keeps as well.
	answer, err = service.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: "project-2"}))
	if err != nil {
		t.Fatal(err)
	}
	if answer.Msg.GetSource() != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || answer.Msg.GetFile() != "" {
		t.Fatalf("Another repository's project got %v, want the shipped workflow.", answer.Msg.GetSource())
	}
	if w, err := kept(keep(workflow.Shipped())); err != nil || !proto.Equal(w, workflow.Shipped().Workflow) {
		t.Fatalf("The shipped workflow did not keep (%v).", err)
	}

	for id, code := range map[string]connect.Code{"missing": connect.CodeNotFound, "": connect.CodeInvalidArgument} {
		if _, err := service.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: id})); connect.CodeOf(err) != code {
			t.Errorf("The project %q answered %v, want %v.", id, connect.CodeOf(err), code)
		}
	}
}
