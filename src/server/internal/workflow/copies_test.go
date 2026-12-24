package workflow_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// A run keeps the version of its workflow. A later version reaches the next run only, and the kept
// copy stays. GetWorkflow answers with the version of the project's newest run.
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
		_, err := tx.Exec(ctx, `CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, archived boolean NOT NULL DEFAULT false, import_request_id text, kind text);
INSERT INTO projects VALUES ('project-1', '`+repo+`'), ('project-2', 'another-repository')`)
		return err
	})
	if err := db.Migrate(t.Context(), workflow.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	workflowtest.RoleTexts(t, db)

	own := proto.CloneOf(workflow.Shipped().Workflow)
	own.Id, own.Name = "own-loop", "Own loop"
	workflowtest.Run(t, db, "project-1", own)
	service := workflow.NewService(db)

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
	}); err != nil || first.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER {
		t.Fatalf("The project's workflow came from %v (%v), want the server's version.", first.Source, err)
	}
	sum := keep(first)
	if string(sum) != string(first.SHA256[:]) || string(keep(first)) != string(sum) {
		t.Fatal("Keeping a copy did not return its SHA-256, or keeping it again changed it.")
	}

	// The owner saves a later version. The project's run keeps its version.
	later := proto.CloneOf(own)
	later.Name = "Own loop 2"
	workflowtest.Save(t, db, later)
	answer, err := service.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: "project-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := answer.Msg; got.GetSource() != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER || got.GetWorkflow().GetName() != "Own loop" || string(got.GetSha256()) != string(sum) {
		t.Fatalf("GetWorkflow answered %v.", got)
	}
	workflowtest.Run(t, db, "project-1", later)
	if answer, err = service.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: "project-1"})); err != nil || answer.Msg.GetWorkflow().GetName() != "Own loop 2" {
		t.Fatalf("The next run has the workflow %v (%v).", answer.Msg.GetWorkflow().GetName(), err)
	}
	old, err := kept(sum)
	if err != nil || !proto.Equal(old, first.Workflow) {
		t.Fatalf("The kept copy changed (%v).", err)
	}
	if _, err := kept(make([]byte, 32)); !errors.Is(err, workflow.ErrNoCopy) {
		t.Fatalf("An unknown copy gave %v, want ErrNoCopy.", err)
	}

	// Another repository's project uses the shipped workflow; a copy of it keeps as well.
	answer, err = service.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: "project-2"}))
	if err != nil {
		t.Fatal(err)
	}
	if answer.Msg.GetSource() != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED {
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
