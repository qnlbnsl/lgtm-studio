package app

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestWorkAppRegistration checks that the assembled server migrates the Board and Workflow parts
// and mounts WorkService: discovery lists it, a watch of a project's sprints and tasks sends its
// snapshot, and GetWorkflow reaches the Workflow part.
func TestWorkAppRegistration(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	t.Run("Work", func(t *testing.T) {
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
	})
	t.Run("Connections", func(t *testing.T) {
		discovery, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
		if err != nil || !slices.Contains(discovery.Msg.GetServices(), lgtmv1connect.ConnectionServiceName) {
			t.Fatalf("The assembled application did not advertise the Connection service: %v.", err)
		}
		client := lgtmv1connect.NewConnectionServiceClient(f.http, f.cfg.PublicURL)
		reply, err := client.ListGitHubAccounts(t.Context(), connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
		if err != nil || len(reply.Msg.GetAccounts()) != 0 {
			t.Fatalf("The list of GitHub accounts on a new server answered %v with %v.", reply, err)
		}
	})
	t.Run("Usage", func(t *testing.T) {
		discovery, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
		if err != nil || !slices.Contains(discovery.Msg.GetServices(), lgtmv1connect.UsageServiceName) {
			t.Fatalf("The assembled application did not advertise the Usage service: %v.", err)
		}
		if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM schema_migrations WHERE part = 'usage' AND version >= 1)`) {
			t.Error("Startup did not apply the Usage manifest.")
		}

		client := lgtmv1connect.NewUsageServiceClient(f.http, f.cfg.PublicURL)
		stream, err := client.WatchAccountUsage(t.Context(), connect.NewRequest(&webv1.WatchAccountUsageRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		if !stream.Receive() || stream.Msg().GetAll() == nil {
			t.Fatalf("The account watch sent no snapshot: %v.", stream.Err())
		}
		read, err := client.GetUsage(t.Context(), connect.NewRequest(&webv1.GetUsageRequest{
			From: timestamppb.New(time.Now().Add(-time.Hour)), Until: timestamppb.New(time.Now()),
			GroupBy: webv1.UsageDimension_USAGE_DIMENSION_PROJECT,
		}))
		if err != nil || read.Msg.GetPeriodTotal().GetTokens() != 0 || len(read.Msg.GetGroups()) != 0 {
			t.Errorf("An empty ledger read %v with %v.", read, err)
		}
	})
	t.Run("Reviews", func(t *testing.T) {
		client := lgtmv1connect.NewWorkServiceClient(f.http, f.cfg.PublicURL)
		watch, err := client.WatchReviews(t.Context(), connect.NewRequest(&webv1.WatchReviewsRequest{ProjectId: "project-1"}))
		if err != nil {
			t.Fatal(err)
		}
		defer watch.Close()
		if !watch.Receive() || watch.Msg().GetAll() == nil {
			t.Fatalf("The watch of reviews sent no snapshot: %v.", watch.Err())
		}
		req := connect.NewRequest(&webv1.DecideStatementRequest{SeriesId: "series-1", Statement: "E2",
			Decision: webv1.StatementDecision_STATEMENT_DECISION_KEEP})
		req.Header().Set(store.RequestKeyHeader, "0190a000-0000-7000-8000-00000000c001")
		if _, err := client.DecideStatement(t.Context(), req); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("DecideStatement of an unknown series returned %v, want not_found from the Reviews part.", err)
		}
	})
}
