package link

import (
	"context"
	"errors"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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
	// A document tool first reads the file, then may request a conditional
	// save. Each step runs once, between fully authorized attempts.
	step    func(context.Context)
	results map[string]any
	release func()
	Finish  ToolCompletion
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
func (q *Questions) Open() bool { return len(q.open) > 0 || q.step != nil }

// Answer asks every open question. The caller holds no transaction.
func (q *Questions) Answer(ctx context.Context) {
	if q.step != nil {
		run := q.step
		q.step = nil
		run(ctx)
	}
	if len(q.open) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, questionLimit)
	defer cancel()
	q.answers = map[string]any{}
	for key, question := range q.open {
		q.answers[key] = question(ctx)
	}
	q.open = nil
}

// ToolStep schedules bounded work after rollback. The result is available
// when Link reruns the handler. A file lock can outlive the work until the
// final receipt commits. Neither callback may retain a transaction.
func ToolStep[T any](ctx context.Context, name string, work func(context.Context) (T, func())) (*T, error) {
	q, ok := ctx.Value(questionsKey{}).(*Questions)
	if !ok || q.step != nil {
		return nil, errors.New("No tool step is available.")
	}
	if previous, ok := q.results[name]; ok {
		return previous.(*T), nil
	}
	if q.results == nil {
		q.results = make(map[string]any)
	}
	q.step = func(ctx context.Context) {
		value, release := work(ctx)
		q.results[name] = &value
		if release != nil {
			q.release = release
		}
	}
	return nil, nil
}

func (q *Questions) Close() {
	if q.release != nil {
		q.release()
	}
}

// ToolCompletion records the outcome of an already authorized external
// write. It must not repeat that write or evaluate a new request.
type ToolCompletion func(*store.Tx) (*linkv1.CallToolResponse, error)

// FinalToolStep runs the write after rollback. Unlike a lookup, it produces
// a final answer and a notice, without another authorization pass.
func FinalToolStep(ctx context.Context, run func(context.Context) ToolCompletion) (*linkv1.CallToolResponse, error) {
	q, ok := ctx.Value(questionsKey{}).(*Questions)
	if !ok || q.step != nil || q.Finish != nil {
		return nil, errors.New("No final tool step is available.")
	}
	q.step = func(ctx context.Context) { q.Finish = run(ctx) }
	return &linkv1.CallToolResponse{}, nil
}
