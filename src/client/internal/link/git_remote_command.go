package link

import (
	"context"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/publish"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// validCheckoutPush screens the identifiers and bounded fields before saving the command.
func (h *commandHandler) validCheckoutPush(req *linkv1.PushCheckout) bool {
	if req == nil || !validCommandID(req.GetFolderId()) || !validLinkCommandID(req.GetOperationId()) ||
		!commandString(req.GetResolvedPath(), resolvedPathLimit) {
		return false
	}
	spec := req.GetSpec()
	for _, input := range []struct {
		value string
		limit int
	}{
		{req.GetFolderId(), 36}, {req.GetOperationId(), 36}, {req.GetResolvedPath(), resolvedPathLimit},
		{spec.GetExpectedBranch(), worktreeBranchMax}, {spec.GetExpectedHead(), commitLimit},
		{spec.GetUpstream().GetRemote(), 255}, {spec.GetUpstream().GetRef(), 1024},
	} {
		if !commandString(input.value, input.limit) || h.filter.containsSecret(input.value) {
			return false
		}
	}
	return true
}

func (h *commandHandler) startCheckoutPush(ctx context.Context, attempt commandAttempt, req *linkv1.PushCheckout,
	clock serverClock, admission, expiry time.Time) error {
	if h.remoteLocator == nil || h.remoteTokens == nil {
		return h.finishCommand(ctx, attempt, outcomeUnsupported)
	}
	h.work[attempt.id] = &runnerWork{attempt: attempt, kind: folderPush}
	machine := h.state.GetName()
	go func() {
		completion := runnerCompletion{id: attempt.id, outcome: outcomeExpired}
		if clock.canStart(admission, expiry) {
			runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			defer cancel()
			completion.push = publish.PushCheckout(runCtx, *h.remoteLocator, req, machine,
				func(ctx context.Context) (*linkv1.GetPushTokenResponse, error) {
					tokenCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
					defer cancel()
					return h.remoteTokens(tokenCtx, req.GetFolderId(), req.GetOperationId())
				})
			completion.outcome = outcomeFailed
			switch completion.push.GetGitRemote().GetState() {
			case checkout.RemoteSucceeded, checkout.RemoteUpToDate:
				completion.outcome = outcomeDone
			}
		}
		h.complete(ctx, completion)
	}()
	return nil
}
