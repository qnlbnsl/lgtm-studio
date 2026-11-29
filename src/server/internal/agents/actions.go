package agents

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// errActionsStub is a stub of the test writer. Item 4 of the Agents plan replaces this file.
var errActionsStub = errors.New("The agent action is not built yet.")

// SendMessage is a stub of the test writer. Item 4 of the Agents plan implements it.
func (s *Service) SendMessage(context.Context, *connect.Request[webv1.SendMessageRequest]) (*connect.Response[webv1.SendMessageResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errActionsStub)
}

// CancelReply is a stub of the test writer. Item 4 of the Agents plan implements it.
func (s *Service) CancelReply(context.Context, *connect.Request[webv1.CancelReplyRequest]) (*connect.Response[webv1.CancelReplyResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errActionsStub)
}

// StopAgent is a stub of the test writer. Item 4 of the Agents plan implements it.
func (s *Service) StopAgent(context.Context, *connect.Request[webv1.StopAgentRequest]) (*connect.Response[webv1.StopAgentResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errActionsStub)
}
