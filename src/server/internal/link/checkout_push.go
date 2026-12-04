package link

import (
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// encodeCheckoutPush validates the result against the head in the stored command.
func encodeCheckoutPush(payload []byte, push *linkv1.PushBranchResult, outcome SettlementOutcome) ([]byte, error) {
	command := new(linkv1.Command)
	if err := proto.Unmarshal(payload, command); err != nil || command.GetPushCheckout() == nil {
		return nil, errStoredCommand
	}
	remote := push.GetGitRemote()
	state := remote.GetState()
	reason := push.GetFailureReason()
	if state < linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED || state > linkv1.GitRemoteState_GIT_REMOTE_STATE_UNSUPPORTED ||
		remote.Head != nil && !actionCommit.MatchString(remote.GetHead()) ||
		(reason != linkv1.PushFailureReason_PUSH_FAILURE_REASON_UNSPECIFIED &&
			reason != linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED &&
			reason != linkv1.PushFailureReason_PUSH_FAILURE_REASON_SIGNING_NEEDS_UNLOCK) ||
		(push.GetFailure() != "" && !validRequiredReportText(push.GetFailure(), 512)) {
		return nil, ErrInvalidMessage
	}
	success := state == linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED || state == linkv1.GitRemoteState_GIT_REMOTE_STATE_UP_TO_DATE
	if success {
		if outcome != OutcomeDone || push.GetLocalCommit() != command.GetPushCheckout().GetSpec().GetExpectedHead() ||
			!actionCommit.MatchString(push.GetRemoteCommit()) || remote.GetHead() != push.GetRemoteCommit() ||
			push.GetFailure() != "" || reason != linkv1.PushFailureReason_PUSH_FAILURE_REASON_UNSPECIFIED {
			return nil, ErrInvalidMessage
		}
	} else if outcome != OutcomeFailed || push.GetPublished() != 0 || push.GetLocalCommit() != "" || push.GetRemoteCommit() != "" {
		return nil, ErrInvalidMessage
	}
	// The website shows typed refusals. The existing publisher hook receives the failure reason.
	return proto.Marshal(&linkv1.PushBranchResult{
		RemoteCommit: push.GetRemoteCommit(), LocalCommit: push.GetLocalCommit(), Published: push.GetPublished(),
		FailureReason: reason, GitRemote: &linkv1.GitRemoteResult{State: state, Head: remote.Head},
	})
}
