package agents

import (
	"context"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// WatchThread is a stub of the test writer for Agents item 3.
func (s *Service) WatchThread(_ context.Context, _ *connect.Request[webv1.WatchThreadRequest], _ *connect.ServerStream[webv1.WatchThreadResponse]) error {
	return nil
}

// threadSnapshotResponse is a stub of the test writer for the thread snapshot sender.
func threadSnapshotResponse(_ int64, _ []*webv1.ThreadItem, _ uint64, _ bool) *webv1.WatchThreadResponse {
	return nil
}
