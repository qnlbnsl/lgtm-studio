package agents

import (
	"errors"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errActionNoAgent      = store.NewDomainError("The agent was not found.")
	errActionNoTurn       = store.NewDomainError("The turn was not found.")
	errActionOffline      = store.NewDomainError("The machine is not connected.")
	errActionEnded        = store.NewDomainError("The agent has ended.")
	errActionStopping     = store.NewDomainError("The agent is stopping.")
	errActionStarting     = store.NewDomainError("The agent is starting.")
	errHandoffUnavailable = store.NewDomainError("The agent has no tool that saves a handoff.")
	errActionAnswering    = store.NewDomainError("The agent is already answering.")
	errFileReference      = store.NewDomainError("A file reference must name a valid path in this agent's checkout.")
	errReferenceLimit     = store.NewDomainError("The message and the lines of its references are longer than 32,768 bytes.")
	errActionInternal     = store.NewDomainError("The server could not complete the request.")
)

func invalidActionID() error {
	return agentActionError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
}

func agentActionError(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

// publicRefusal returns a refusal of the workflow inside an error as the error of a website call, or nil.
// The store removes the details of a foreign error, so a write calls it before it returns.
func publicRefusal(err error) error {
	var refusal *WorkerRefusal
	if errors.As(err, &refusal) {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(refusal.Sentence))
	}
	return nil
}

func agentActionWriteError(err error) error {
	switch {
	case errors.Is(err, errReferenceUnknown), errors.Is(err, errFileReference), errors.Is(err, errReferenceLimit):
		return connect.NewError(connect.CodeInvalidArgument, err)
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
	case errors.Is(err, errChatPromoting), errors.Is(err, errChatMachine), errors.Is(err, errChatCapacity), errors.Is(err, errChatIsolation), errors.Is(err, errGlobalChatAction),
		errors.Is(err, errResumeSessionChanged), errors.Is(err, errChatParent), errors.Is(err, errChoiceUnavailable),
		errors.Is(err, errModeChanging), errors.Is(err, errModeSession), errors.Is(err, harnesssettings.ErrInteractiveUnavailable),
		errors.Is(err, errUsageHeld), errors.Is(err, projects.ErrPaused), errors.Is(err, errHandoffUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errActionEnded):
		return connect.NewError(connect.CodeFailedPrecondition, errActionEnded)
	case errors.Is(err, errActionStopping):
		return connect.NewError(connect.CodeFailedPrecondition, errActionStopping)
	case errors.Is(err, errActionStarting):
		return connect.NewError(connect.CodeFailedPrecondition, errActionStarting)
	case errors.Is(err, errActionAnswering):
		return connect.NewError(connect.CodeFailedPrecondition, errActionAnswering)
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return connect.NewError(connect.CodeInternal, errActionInternal)
}
