// Package machinecalls holds the service stream of each machine and the calls that the server makes
// on it for the website's pages, stage 2, part 9. A machine call is not a command: the server stores
// nothing of it except the receipt of a changing call, and a call that a lost stream cuts off fails.
package machinecalls

import (
	"errors"
	"time"

	"connectrpc.com/connect"
)

// The production limits of the service stream, from the design of part 9.
const (
	// ChunkBytes is the most bytes that one CallBytes carries.
	ChunkBytes = 32 << 10
	// creditWindow is how many chunks of one call a sender may have that the receiver has not
	// credited. Each side starts with this credit for each call.
	creditWindow = 8
	// creditBatch is how many received chunks the server credits back at once.
	creditBatch = creditWindow / 2
	// defaultMaxOpen is how many calls a machine may have open at once.
	defaultMaxOpen = 64
	// defaultReply is how long a call waits for its reply.
	defaultReply = 20 * time.Second
	// defaultIdle is how long a call that carries bytes waits for its next message.
	defaultIdle = 60 * time.Second
)

// Limits holds the limits that a test may lower. A zero field means the production value.
type Limits struct {
	// Reply is how long a call waits for its reply after its last frame was sent (production 20
	// seconds).
	Reply time.Duration
	// Idle is how long a call that carries bytes waits for its next message (production 60
	// seconds).
	Idle time.Duration
	// MaxOpen is how many calls a machine may have open at once (production 64).
	MaxOpen int
}

func (l Limits) withDefaults() Limits {
	if l.Reply <= 0 {
		l.Reply = defaultReply
	}
	if l.Idle <= 0 {
		l.Idle = defaultIdle
	}
	if l.MaxOpen <= 0 {
		l.MaxOpen = defaultMaxOpen
	}
	return l
}

// The fixed sentences of the service stream.
const (
	sentenceNotConnected = "The machine is not connected."
	sentenceNoAnswer     = "The machine did not answer in time."
	sentenceBusy         = "The machine is busy."
	sentenceBroken       = "The machine broke the rules of the service stream."
	sentenceReplaced     = "A newer service stream of this machine replaced this one."
	sentenceInProgress   = "The call is already in progress."
	sentenceFirstFrame   = "The service stream must start with ServeOpen."
)

// errReplaced is the cause that ends an older service stream when a newer one arrives.
var errReplaced = errors.New(sentenceReplaced)

// NotConnected is the refusal of a call whose machine has no service stream, or whose stream ended.
func NotConnected() error {
	return connect.NewError(connect.CodeUnavailable, errors.New(sentenceNotConnected))
}

func noAnswer() error {
	return connect.NewError(connect.CodeDeadlineExceeded, errors.New(sentenceNoAnswer))
}

func busy() error {
	return connect.NewError(connect.CodeResourceExhausted, errors.New(sentenceBusy))
}

func broken() error {
	return connect.NewError(connect.CodeInternal, errors.New(sentenceBroken))
}
