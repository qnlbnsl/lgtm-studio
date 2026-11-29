package agents

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errActionNoAgent   = store.NewDomainError("The agent was not found.")
	errActionNoTurn    = store.NewDomainError("The turn was not found.")
	errActionOffline   = store.NewDomainError("The machine is not connected.")
	errActionEnded     = store.NewDomainError("The agent has ended.")
	errActionStopping  = store.NewDomainError("The agent is stopping.")
	errActionStarting  = store.NewDomainError("The agent is starting.")
	errActionAnswering = store.NewDomainError("The agent is already answering.")
	errActionInternal  = store.NewDomainError("The server could not complete the request.")
)

func invalidActionID() error {
	return agentActionError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
}

func agentActionError(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

func agentActionWriteError(err error) error {
	switch {
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	case errors.Is(err, machines.ErrNoMachine):
		return agentActionError(connect.CodeNotFound, "The machine was not found.")
	case errors.Is(err, errActionNoAgent):
		return connect.NewError(connect.CodeNotFound, errActionNoAgent)
	case errors.Is(err, errActionNoTurn):
		return connect.NewError(connect.CodeNotFound, errActionNoTurn)
	case errors.Is(err, errActionOffline):
		return connect.NewError(connect.CodeUnavailable, errActionOffline)
	case errors.Is(err, errActionEnded):
		return connect.NewError(connect.CodeFailedPrecondition, errActionEnded)
	case errors.Is(err, errActionStopping):
		return connect.NewError(connect.CodeFailedPrecondition, errActionStopping)
	case errors.Is(err, errActionStarting):
		return connect.NewError(connect.CodeFailedPrecondition, errActionStarting)
	case errors.Is(err, errActionAnswering):
		return connect.NewError(connect.CodeFailedPrecondition, errActionAnswering)
	case errors.Is(err, context.Canceled):
		return agentActionError(connect.CodeCanceled, "The request was canceled.")
	case errors.Is(err, context.DeadlineExceeded):
		return agentActionError(connect.CodeDeadlineExceeded, "The request timed out.")
	}
	var dbErr *store.Error
	if errors.As(err, &dbErr) {
		if dbErr.Outcome() == store.OutcomeUnknown {
			return agentActionError(connect.CodeUnavailable, "The database did not confirm whether the write committed.")
		}
		if dbErr.Retryable() {
			return agentActionError(connect.CodeAborted, "The database was busy, retry the request.")
		}
		return agentActionError(connect.CodeUnavailable, "The server cannot reach its database, try again.")
	}
	return connect.NewError(connect.CodeInternal, errActionInternal)
}
