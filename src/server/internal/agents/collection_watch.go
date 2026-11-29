package agents

import (
	"context"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// WatchAgents is a stub of the test writer.
func (s *Service) WatchAgents(context.Context, *connect.Request[webv1.WatchAgentsRequest], *connect.ServerStream[webv1.WatchAgentsResponse]) error {
	return nil
}

// WatchHarnessChoices is a stub of the test writer.
func (s *Service) WatchHarnessChoices(context.Context, *connect.Request[webv1.WatchHarnessChoicesRequest], *connect.ServerStream[webv1.WatchHarnessChoicesResponse]) error {
	return nil
}
