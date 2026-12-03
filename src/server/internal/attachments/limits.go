package attachments

import (
	"errors"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The limits of attachments. Each holds while the bytes arrive.
const (
	// PartSize is the largest part of an upload and of a read, in bytes.
	PartSize = 1 << 20
	// FileLimit is the largest file, the mock's limit of 100 MB.
	FileLimit = 100 << 20
	// MessageCount is the most attachments that one message names, and the most unsent
	// attachments that one agent holds.
	MessageCount = 10
	// MessageBytes is the most bytes of the attachments of one message, and of the unsent
	// attachments of one agent.
	MessageBytes = 200 << 20
	// declaredTypeLimit bounds the declared type, which is kept for a diagnostic only.
	declaredTypeLimit = 255
	// unsentLifetime is how long an unsent attachment is kept.
	unsentLifetime = 24 * time.Hour
	// sweepInterval is how often the sweep deletes unsent attachments.
	sweepInterval = 10 * time.Minute
)

// The sentences of the refusals.
const (
	sentenceNotFound   = "The attachment was not found."
	sentenceTooMany    = "The message holds too many files."
	sentenceInvalid    = "The request body is invalid."
	sentenceMismatch   = "The part does not match the upload."
	sentenceNotReady   = "An attachment is not ready to send."
	sentenceNoAgent    = "The agent was not found."
	sentenceSignIn     = "Sign in to continue."
	sentenceOutOfRange = "The offset is past the end of the attachment."
	sentenceInternal   = "The server could not complete the request."
)

var (
	errNotFound   = store.NewDomainError(sentenceNotFound)
	errTooMany    = store.NewDomainError(sentenceTooMany)
	errMismatch   = store.NewDomainError(sentenceMismatch)
	errNoAgent    = store.NewDomainError(sentenceNoAgent)
	errOutOfRange = store.NewDomainError(sentenceOutOfRange)
	// ErrNotReady refuses a message that names an attachment of another agent, an unfinished
	// upload, or an attachment that a message already named.
	ErrNotReady = store.NewDomainError(sentenceNotReady)
	// ErrTooMany refuses a message whose attachments pass the count or the total of a message.
	ErrTooMany = errTooMany
)

// tooLarge is the refusal of a file over the limit, in the mock's words.
func tooLarge(name string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(name+" is larger than 100 MB"))
}

// Refusal turns an error of this part into the call's refusal, or returns nil for any other error.
// The Agents part uses it for the attachments of SendMessage.
func Refusal(err error) error {
	switch {
	case errors.Is(err, errNotFound):
		return connect.NewError(connect.CodeNotFound, errNotFound)
	case errors.Is(err, errTooMany):
		return connect.NewError(connect.CodeResourceExhausted, errTooMany)
	case errors.Is(err, errMismatch):
		return connect.NewError(connect.CodeFailedPrecondition, errMismatch)
	case errors.Is(err, ErrNotReady):
		return connect.NewError(connect.CodeFailedPrecondition, ErrNotReady)
	case errors.Is(err, errNoAgent):
		return connect.NewError(connect.CodeNotFound, errNoAgent)
	case errors.Is(err, errOutOfRange):
		return connect.NewError(connect.CodeOutOfRange, errOutOfRange)
	}
	return nil
}

// Limits holds the times of the part that a test may shorten. A zero field means the production
// value.
type Limits struct {
	// Unsent is how long an unsent attachment is kept (production 24 hours).
	Unsent time.Duration
	// Sweep is the interval of the sweep (production ten minutes).
	Sweep time.Duration
}
