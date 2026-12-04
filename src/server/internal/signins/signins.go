// Package signins keeps the sign-ins of harnesses that the server holds and hands to machines.
//
// A sign-in belongs to one harness. Its secret lives only in OpenBao: a shared token, key or cloud
// platform document under sign-ins/<id>, which serves every machine, and a machine session under
// sign-ins/<id>/machines/<machine id>. PostgreSQL keeps the identifier, harness, name, place in the
// order, enabled state, model for new agents, revisions and times, and the state of each sign-in on
// each machine. No reply of the public interface, no log line, no stored command, no event and no
// row holds a secret. A machine fetches a secret with GetSignIn, a call beside its stream, and
// stores a renewed session with PutSignIn. Stage 2, part 6.
package signins

import (
	"context"
	"errors"
	"regexp"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Secrets keeps a value by name in OpenBao. A value is never logged or returned in a reply.
type Secrets interface {
	// WriteSecret stores value under name, and replaces an earlier value.
	WriteSecret(ctx context.Context, name string, value []byte) error
	// ReadSecret returns the value under name, and false when none is stored.
	ReadSecret(ctx context.Context, name string) ([]byte, bool, error)
	// DeleteSecret removes the value under name and every earlier version of it. A name without
	// a value is not an error.
	DeleteSecret(ctx context.Context, name string) error
}

// The harnesses whose sign-ins the server keeps.
const (
	HarnessClaude      = "claude"
	HarnessCodex       = "codex"
	HarnessAntigravity = "antigravity"
	HarnessCursor      = "cursor"
)

// Bounds of the contract.
const (
	maxNameBytes     = 64
	maxTokenBytes    = 4096
	maxModelBytes    = 128
	maxSessionBytes  = 32768
	topic            = "sign_ins"
	forgetTimeout    = 10 * time.Second
	describeLifetime = 5 * time.Minute
)

// lowerUUID is a lowercase UUID of 36 bytes, the form of a sign-in and an attempt identifier.
var lowerUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// The fixed sentences of the refusals. None of them repeats a value of the request.
var (
	errInvalidHarness  = errors.New("The harness has no sign-ins on this server.")
	errInvalidName     = errors.New("The name must be 1 to 64 bytes of text.")
	errInvalidToken    = errors.New("The token must be 1 to 4,096 printable characters without spaces.")
	errInvalidSecret   = errors.New("This harness does not accept that kind of secret.")
	errInvalidModel    = errors.New("The model must be at most 128 bytes.")
	errInvalidID       = errors.New("The sign-in identifier is invalid.")
	errInvalidMachine  = errors.New("The machine identifier is invalid.")
	errSecretKind      = store.NewDomainError("This harness does not accept that kind of secret.")
	errNameTaken       = store.NewDomainError("Another sign-in of this harness has that name.")
	errNoSignIn        = store.NewDomainError("The sign-in does not exist.")
	errNoMachine       = store.NewDomainError("The machine does not exist.")
	errTurnedOff       = store.NewDomainError("The sign-in is turned off.")
	errNotUsable       = store.NewDomainError("The sign-in cannot be used on this machine.")
	errNoSecret        = store.NewDomainError("The sign-in holds no secret for this machine.")
	errNotHandedOut    = store.NewDomainError("No command or current start of this machine names the sign-in.")
	errNoSession       = store.NewDomainError("This machine has no session of the sign-in.")
	errNoAttempt       = store.NewDomainError("The attempt is not a waiting attempt of this machine.")
	errInvalidDocument = store.NewDomainError("The session document is invalid.")
	errVault           = store.NewDomainError("The server could not reach OpenBao.")
	errInternal        = errors.New("The server could not complete the request.")
)

// validHarness reports whether this part keeps sign-ins of the harness.
func validHarness(harness string) bool {
	switch harness {
	case HarnessClaude, HarnessCodex, HarnessAntigravity, HarnessCursor:
		return true
	}
	return false
}

// validName accepts 1 to 64 bytes of UTF-8 text without control characters.
func validName(name string) bool {
	if name == "" || len(name) > maxNameBytes || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validToken accepts 1 to 4,096 bytes of printable ASCII without spaces.
func validToken(token string) bool {
	if token == "" || len(token) > maxTokenBytes {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 0x21 || token[i] > 0x7e {
			return false
		}
	}
	return true
}

// validModel accepts 1 to 128 bytes of printable ASCII without spaces.
func validModel(model string) bool {
	return len(model) <= maxModelBytes && validToken(model)
}

// tokenName names the OpenBao entry of a sign-in's shared secret.
func tokenName(id string) string { return "sign-ins/" + id }

// sessionName names the OpenBao entry of one machine's session of a sign-in.
func sessionName(id, machineID string) string { return "sign-ins/" + id + "/machines/" + machineID }

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// publicError maps a failure to a code and a fixed sentence. No sentence carries a secret or a
// value of the request.
func publicError(err error) error {
	var connectErr *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &connectErr):
		return connectErr
	case errors.Is(err, errSecretKind):
		return connect.NewError(connect.CodeInvalidArgument, errSecretKind)
	case errors.Is(err, errInvalidPlatform), errors.Is(err, errPlatformFields):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNameTaken):
		return connect.NewError(connect.CodeAlreadyExists, errNameTaken)
	case errors.Is(err, errNoSignIn):
		return connect.NewError(connect.CodeNotFound, errNoSignIn)
	case errors.Is(err, errNoMachine):
		return connect.NewError(connect.CodeNotFound, errNoMachine)
	case errors.Is(err, errTurnedOff):
		return connect.NewError(connect.CodeFailedPrecondition, errTurnedOff)
	case errors.Is(err, errNotUsable):
		return connect.NewError(connect.CodeFailedPrecondition, errNotUsable)
	case errors.Is(err, errNoSecret):
		return connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
	case errors.Is(err, errNotHandedOut):
		return connect.NewError(connect.CodePermissionDenied, errNotHandedOut)
	case errors.Is(err, errNoSession):
		return connect.NewError(connect.CodeFailedPrecondition, errNoSession)
	case errors.Is(err, errNoAttempt):
		return connect.NewError(connect.CodeFailedPrecondition, errNoAttempt)
	case errors.Is(err, errInvalidDocument):
		return connect.NewError(connect.CodeInvalidArgument, errInvalidDocument)
	case errors.Is(err, errVault):
		return connect.NewError(connect.CodeUnavailable, errVault)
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
