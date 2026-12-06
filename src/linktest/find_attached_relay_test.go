package linktest

import (
	"context"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// The relays of the paired checks forward FindAttachedFolder, which a look or an Add calls before
// it returns facts or writes a mark (issue 1977). Without these forwards the embedded handler
// answers `unimplemented`, and every Add of the paired checks is refused as not readable.

func (r *relay) FindAttachedFolder(ctx context.Context, call *connect.Request[linkv1.FindAttachedFolderRequest]) (*connect.Response[linkv1.FindAttachedFolderResponse], error) {
	return forwardFindAttachedFolder(ctx, r.upstream, call)
}

func (p *sprintFiveOutputTap) FindAttachedFolder(ctx context.Context, call *connect.Request[linkv1.FindAttachedFolderRequest]) (*connect.Response[linkv1.FindAttachedFolderResponse], error) {
	return forwardFindAttachedFolder(ctx, p.upstream, call)
}

func forwardFindAttachedFolder(ctx context.Context, upstream linkv1connect.LinkServiceClient, call *connect.Request[linkv1.FindAttachedFolderRequest]) (*connect.Response[linkv1.FindAttachedFolderResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := upstream.FindAttachedFolder(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}
