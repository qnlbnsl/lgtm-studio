package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

// Stage 1, part 5: the calls of the repositories in full reach the Projects service. An unrouted
// call would be answered by the router's own placeholder instead of the service.
func checkRepositoryRoutes(t *testing.T, fixture sessionDatabase, token string) {
	t.Helper()
	server := startHTTP2(t, projectRouter(t, fixture, &projectRouterProbe{}))
	client := webrpc.NewProjectServiceClient(server.Client(), server.URL)
	calls := map[string]func(context.Context) error{
		"TrackRepository": func(ctx context.Context) error {
			_, err := client.TrackRepository(ctx, withSession(connect.NewRequest(&webv1.TrackRepositoryRequest{}), token))
			return err
		},
		"UntrackRepository": func(ctx context.Context) error {
			_, err := client.UntrackRepository(ctx, withSession(connect.NewRequest(&webv1.UntrackRepositoryRequest{}), token))
			return err
		},
		"SetUpRepository": func(ctx context.Context) error {
			_, err := client.SetUpRepository(ctx, withSession(connect.NewRequest(&webv1.SetUpRepositoryRequest{}), token))
			return err
		},
		"UpdateProject": func(ctx context.Context) error {
			_, err := client.UpdateProject(ctx, withSession(connect.NewRequest(&webv1.UpdateProjectRequest{}), token))
			return err
		},
		"ArchiveProject": func(ctx context.Context) error {
			_, err := client.ArchiveProject(ctx, withSession(connect.NewRequest(&webv1.ArchiveProjectRequest{}), token))
			return err
		},
		"ApproveMerge": func(ctx context.Context) error {
			_, err := client.ApproveMerge(ctx, withSession(connect.NewRequest(&webv1.ApproveMergeRequest{}), token))
			return err
		},
		"DeclineMerge": func(ctx context.Context) error {
			_, err := client.DeclineMerge(ctx, withSession(connect.NewRequest(&webv1.DeclineMergeRequest{}), token))
			return err
		},
		"PauseProject": func(ctx context.Context) error {
			_, err := client.PauseProject(ctx, withSession(connect.NewRequest(&webv1.PauseProjectRequest{}), token))
			return err
		},
		"ResumeProject": func(ctx context.Context) error {
			_, err := client.ResumeProject(ctx, withSession(connect.NewRequest(&webv1.ResumeProjectRequest{}), token))
			return err
		},
		"ActOnStalledWork": func(ctx context.Context) error {
			_, err := client.ActOnStalledWork(ctx, withSession(connect.NewRequest(&webv1.ActOnStalledWorkRequest{}), token))
			return err
		},
		"ReadBaseBranch": func(ctx context.Context) error {
			_, err := client.ReadBaseBranch(ctx, withSession(connect.NewRequest(&webv1.ReadBaseBranchRequest{}), token))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := call(t.Context())
			// The probe leaves the call to the generated stub, which names the procedure.
			if connect.CodeOf(err) != connect.CodeUnimplemented || !strings.Contains(err.Error(), "ProjectService."+name) {
				t.Errorf("%s answered %v, want the Projects service's own answer.", name, err)
			}
		})
	}
}

func withSession[T any](req *connect.Request[T], token string) *connect.Request[T] {
	req.Header().Set("Cookie", (&http.Cookie{Name: auth.CookieName, Value: token}).String())
	return req
}
