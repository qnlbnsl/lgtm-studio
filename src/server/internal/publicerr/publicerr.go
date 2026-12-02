// Package publicerr gives a stopped request and a failure of the database their public errors.
//
// Every part of the server answers these five outcomes with the same code and sentence, so a
// change of one sentence reaches every screen at once. The sentences are statements.
package publicerr

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The sentences of the five outcomes.
const (
	Canceled    = "The request was canceled."
	TimedOut    = "The request timed out."
	Unconfirmed = "The database did not confirm whether the write committed."
	Busy        = "The database was busy, and the request was rolled back."
	Unreachable = "The server cannot reach its database."
)

// databaseOutcome is what the store reports about a failed transaction. *store.Error has it.
type databaseOutcome interface {
	error
	Outcome() store.Outcome
	Retryable() bool
}

// Of returns the public error of a canceled request, a request past its deadline, or a failure
// of the database. It returns nil for every other error.
func Of(err error) error {
	var dbErr databaseOutcome
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, errors.New(Canceled))
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, errors.New(TimedOut))
	case !errors.As(err, &dbErr):
		return nil
	case dbErr.Outcome() == store.OutcomeUnknown:
		return connect.NewError(connect.CodeUnavailable, errors.New(Unconfirmed))
	case dbErr.Retryable():
		return connect.NewError(connect.CodeAborted, errors.New(Busy))
	default:
		return DatabaseUnreachable()
	}
}

// OrUnreachable returns Of(err), and the error of an unreachable database for every other error
// except nil.
func OrUnreachable(err error) error {
	if err == nil {
		return nil
	}
	if public := Of(err); public != nil {
		return public
	}
	return DatabaseUnreachable()
}

// DatabaseUnreachable returns the public error of a database that the server cannot reach.
func DatabaseUnreachable() error {
	return connect.NewError(connect.CodeUnavailable, errors.New(Unreachable))
}
