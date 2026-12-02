package connections

import (
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// publicError maps a failure to a code and a fixed sentence. No sentence carries a token, a
// value of GitHub's reply, or a value of the request.
func publicError(err error) error {
	var connectErr *connect.Error
	switch {
	case errors.As(err, &connectErr):
		return connectErr
	case errors.Is(err, errRefused):
		return connect.NewError(connect.CodeInvalidArgument, errRefused)
	case errors.Is(err, errGitHub):
		return connect.NewError(connect.CodeUnavailable, errGitHub)
	case errors.Is(err, errGitHubReply):
		return connect.NewError(connect.CodeUnavailable, errGitHubReply)
	case errors.Is(err, errVault):
		return connect.NewError(connect.CodeUnavailable, errVault)
	case errors.Is(err, errNoAccount):
		return connect.NewError(connect.CodeNotFound, errNoAccount)
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return connect.NewError(connect.CodeInternal, errInternal)
}
