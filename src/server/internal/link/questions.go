package link

import (
	"context"
	"errors"
	"time"
)

// questionLimit bounds the wait for all answers of one tool call together.
const questionLimit = 15 * time.Second

var errQuestions = errors.New("the tool call asks a machine first")

type questionsKey struct{}

// Questions holds what a tool call needs to know from a machine. The write of a tool call holds the
// lock of the caller's machine, so it never waits for an answer. It ends without a change instead, the
// questions are asked, and the call runs again with the answers.
type Questions struct {
	open    map[string]func(context.Context) any
	answers map[string]any
}

// WithQuestions lets the handlers under the context ask.
func WithQuestions(ctx context.Context) (context.Context, *Questions) {
	q := &Questions{open: map[string]func(context.Context) any{}}
	return q.In(ctx), q
}

// In lets the handlers under the context read the answers.
func (q *Questions) In(ctx context.Context) context.Context {
	return context.WithValue(ctx, questionsKey{}, q)
}

// Ask returns the answer to a question, or nil while it has none. The question must not capture a
// transaction. A question that comes up only in the second run stays without an answer.
func Ask(ctx context.Context, key string, question func(context.Context) any) any {
	q, ok := ctx.Value(questionsKey{}).(*Questions)
	if !ok {
		return nil
	}
	if q.answers == nil {
		q.open[key] = question
	}
	return q.answers[key]
}

// Open says whether a question waits for its answer.
func (q *Questions) Open() bool { return len(q.open) > 0 }

// Answer asks every open question. The caller holds no transaction.
func (q *Questions) Answer(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, questionLimit)
	defer cancel()
	q.answers = map[string]any{}
	for key, question := range q.open {
		q.answers[key] = question(ctx)
	}
	q.open = nil
}
