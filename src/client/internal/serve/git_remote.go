package serve

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/publish"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func (s *Server) gitRemoteCall(c *call, path string, req *linkv1.GitRemote) {
	send := func(frame *linkv1.ServeRequest) {
		_ = c.session.send(frame)
	}
	if s.opts.RemoteCredentials == nil {
		send(remoteReply(c.id, checkout.RemoteResult(checkout.RemoteUnsupported, "")))
		return
	}
	id := req.GetOperationId()
	if !validCallID(id) {
		_ = c.session.send(replyError(c.id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall))
		return
	}

	var entry *receipt
	var run bool
	if req.GetReconcileOnly() {
		entry, _ = s.gitReceipts.lookup(id)
	} else {
		entry, run = s.gitReceipts.begin(id)
	}
	if entry != nil && !run {
		select {
		case <-entry.done:
		case <-c.ctx.Done():
			return
		}
		prior := entry.frames[0].GetReply()
		if !req.GetReconcileOnly() || prior.GetGitRemote().GetState() != checkout.RemoteUnknown {
			send(reply(&linkv1.CallReply{CallId: c.id, Result: prior.GetResult()}))
			return
		}
	}
	ctx := c.ctx
	if run {
		// An admitted write can finish across a broken stream. Reconciliation can then read its receipt.
		ctx = context.WithoutCancel(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, changeLimit)
	defer cancel()
	result, failure := s.runGitRemote(ctx, path, req)
	frame := remoteReply(c.id, result)
	if result.GetState() == checkout.RemoteFailed && failure != "" {
		masked, err := s.screen([]byte(failure))
		if err == nil && len(masked) != 0 {
			frame = replyError(c.id, linkv1.CallErrorKind_CALL_ERROR_KIND_GIT_FAILED, checkout.GitFailureText(string(masked)))
		}
	}
	if run {
		s.gitReceipts.finish(entry, []*linkv1.ServeRequest{frame})
	}
	send(frame)
}

func (s *Server) runGitRemote(ctx context.Context, path string, req *linkv1.GitRemote) (*linkv1.GitRemoteResult, string) {
	credentials := func(ctx context.Context) (*linkv1.GetPushTokenResponse, error) {
		return s.opts.RemoteCredentials(ctx, req.GetFolderId(), req.GetOperationId())
	}
	if req.GetOperation() == linkv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PUSH {
		if !req.GetReconcileOnly() {
			return checkout.RemoteResult(checkout.RemoteUnsupported, ""), ""
		}
		return publish.ReconcileCheckoutPush(ctx, s.opts.Locator, &linkv1.PushCheckout{
			FolderId: req.GetFolderId(), OperationId: req.GetOperationId(), ResolvedPath: path, Spec: req.GetSpec(),
		}, credentials), ""
	}
	opened, err := s.opts.Locator.Open(ctx, path)
	if err != nil {
		if req.GetReconcileOnly() {
			return checkout.RemoteResult(checkout.RemoteUnknown, ""), ""
		}
		return checkout.RemoteResult(checkout.RemoteFailed, ""), ""
	}
	defer opened.Close()
	var failure string
	result := opened.RunRemote(ctx, req, func(ctx context.Context, target checkout.RemoteTarget, observe bool) (string, linkv1.GitRemoteState) {
		tip, state, detail := publish.ReadCheckoutRemote(ctx, opened.Path, target, observe, credentials)
		failure = detail
		return tip, state
	})
	if result.Failure != "" {
		failure = result.Failure
	}
	return result.GitRemoteResult, failure
}

func remoteReply(id string, remote *linkv1.GitRemoteResult) *linkv1.ServeRequest {
	return reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GitRemote{GitRemote: remote}})
}
