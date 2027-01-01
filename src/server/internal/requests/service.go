package requests

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// answerCommandTTL is the lifetime of the command AnswerRequest.
const answerCommandTTL = 2 * time.Minute

// closedLimit is the number of closed requests that a watch's snapshot carries.
const closedLimit = 500

// The feed topics of the part.
const (
	requestsTopic   = "requests"
	settingsTopic   = "permission_settings"
	settingsKey     = "settings"
	refreshKey      = "!refresh"
	requestOwner    = "owner"
	permissionKind  = "permission"
	questionKind    = "question"
	runnerRestarted = "runner_restarted"
)

// CommandLink stores commands for a machine and tells whether its stream is held.
type CommandLink interface {
	EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)
	Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error)
}

// Service answers RequestService and applies the request reports of the machines.
type Service struct {
	store         *store.Store
	sessions      *auth.Sessions
	registry      *machines.Registry
	commands      CommandLink
	follower      *store.Follower
	watchShutdown context.Context
	// tellAgent tells an agent the owner's answer to its ask_owner. Stage 2, part 9, sprint I.
	tellAgent    AgentMessageFunc
	notifyExtras AgentMessageFunc
	// reviews checks and allows the same-vendor reviews that leads ask for.
	reviews ReviewPermissions
	// stops checks and stops the agents that the options of leads name.
	stops AgentStops
}

// NewService creates the Requests service for one server.
func NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink,
	follower *store.Follower, shutdown context.Context,
) *Service {
	return &Service{store: db, sessions: sessions, registry: registry, commands: commands, follower: follower, watchShutdown: shutdown}
}

var (
	errNoRequest         = store.NewDomainError("The request was not found.")
	errNotWaiting        = store.NewDomainError("The request is no longer waiting.")
	errDiscoveryOpen     = store.NewDomainError("The discovery of the import still lacks a result.")
	errDefinitionChanged = store.NewDomainError("The test settings differ from the ones on the screen.")
	errOffline           = store.NewDomainError("The machine is not connected.")
	errNotOffered        = store.NewDomainError("The answer is not one the request offers.")
	errInvalidID         = store.NewDomainError("The request identifier is invalid.")
	errInvalidLevels     = store.NewDomainError("The permission settings are invalid.")
	errInternal          = store.NewDomainError("The server could not complete the request.")
)

// writeError maps an error of a call of the service to its code and sentence.
func writeError(err error) error {
	var connectErr *connect.Error
	switch {
	case errors.As(err, &connectErr):
		return connectErr
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	case errors.Is(err, errNoRequest):
		return connect.NewError(connect.CodeNotFound, errNoRequest)
	case errors.Is(err, errNotWaiting):
		return connect.NewError(connect.CodeFailedPrecondition, errNotWaiting)
	case errors.Is(err, errDiscoveryOpen):
		return connect.NewError(connect.CodeFailedPrecondition, errDiscoveryOpen)
	case errors.Is(err, errDefinitionChanged):
		return connect.NewError(connect.CodeFailedPrecondition, errDefinitionChanged)
	case errors.Is(err, errOffline):
		return connect.NewError(connect.CodeUnavailable, errOffline)
	case errors.Is(err, errNotOffered):
		return connect.NewError(connect.CodeInvalidArgument, errNotOffered)
	case errors.Is(err, errInvalidID):
		return connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	case errors.Is(err, errInvalidLevels):
		return connect.NewError(connect.CodeInvalidArgument, errInvalidLevels)
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return connect.NewError(connect.CodeInternal, errInternal)
}

// recordRequest records a change of a request in the feed. While the Link part repairs a
// machine's history, every change becomes one refresh of the watches.
func recordRequest(ctx context.Context, tx *store.Tx, refresh bool, id string) error {
	if refresh {
		return tx.RecordOnce(store.ChangeRef{Topic: requestsTopic, Key: refreshKey, Change: store.Saved})
	}
	return tx.RecordOnce(store.ChangeRef{Topic: requestsTopic, Key: id, Change: store.Saved})
}

// The service answers every call of RequestService.
var _ lgtmv1connect.RequestServiceHandler = (*Service)(nil)
