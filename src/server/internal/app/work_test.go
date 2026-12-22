package app

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestWorkAppRegistration checks that the assembled server migrates the Board and Workflow parts
// and mounts WorkService: discovery lists it, a watch of a project's sprints and tasks sends its
// snapshot, and GetWorkflow reaches the Workflow part.
func TestWorkAppRegistration(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	discovery, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !slices.Contains(discovery.Msg.GetServices(), lgtmv1connect.WorkServiceName) {
		t.Fatalf("The assembled application did not advertise WorkService: %v.", err)
	}
	for _, part := range []string{"board", "workflow"} {
		if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM schema_migrations WHERE part = $1 AND version >= 1)`, part) {
			t.Errorf("Startup did not apply the manifest of the %s part.", part)
		}
	}

	client := lgtmv1connect.NewWorkServiceClient(f.http, f.cfg.PublicURL)
	sprints, err := client.WatchSprints(t.Context(), connect.NewRequest(&webv1.WatchSprintsRequest{
		Scope: &webv1.WatchSprintsRequest_ProjectId{ProjectId: "project-1"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer sprints.Close()
	if !sprints.Receive() || sprints.Msg().GetAll() == nil {
		t.Fatalf("The watch of sprints sent no snapshot: %v.", sprints.Err())
	}
	tasks, err := client.WatchTasks(t.Context(), connect.NewRequest(&webv1.WatchTasksRequest{ProjectId: "project-1"}))
	if err != nil {
		t.Fatal(err)
	}
	defer tasks.Close()
	if !tasks.Receive() || tasks.Msg().GetAll() == nil {
		t.Fatalf("The watch of tasks sent no snapshot: %v.", tasks.Err())
	}
	_, err = client.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: "project-1"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetWorkflow of an unknown project returned %v, want not_found from the Workflow part.", err)
	}
}
