package projects

import (
	"context"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// WatchProjects is a stub of the test writer.
func (s *Service) WatchProjects(context.Context, *connect.Request[webv1.WatchProjectsRequest], *connect.ServerStream[webv1.WatchProjectsResponse]) error {
	return nil
}
