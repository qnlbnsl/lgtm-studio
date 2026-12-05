package runner

import (
	"context"
	"strings"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The inbox of an interactive start (rules 11 and 13 of
// docs/specs/2026-12-04-interactive-parity-design.md).
//
// A message that the server steers into a running turn waits in the keeper. The hook after a tool
// call adds what waits to the conversation, and the hook at the end of a turn hands it over and lets
// the turn continue. The input box is not touched. The keeper reports each message that a hook took
// as steered before the hook returns, so its report precedes the turn's end.
//
// A message never waits for an idle program here. While the program is idle the server sends a
// Prompt, which the keeper types through the one path that types a prompt (typePrompt). A message
// whose turn ended without a hook, as an interrupted turn ends, leaves the inbox, and the server
// keeps it for its next Prompt, as Steer's steer_only asks.

// nativeMessage is one message in the inbox.
type nativeMessage struct {
	item, turn uint64
	text       string
	// placed is closed when a hook took the message or the start ended. taken says which.
	placed chan struct{}
	taken  bool
	once   sync.Once
}

// place settles the message once.
func (m *nativeMessage) place(taken bool) {
	m.once.Do(func() {
		m.taken = taken
		close(m.placed)
	})
}

// nativeMessageLead introduces a message that a hook adds to the conversation.
const nativeMessageLead = "A message arrived during this turn:\n\n"

// take removes every waiting message, reports each as steered, and returns their text for the
// conversation, or "" when nothing waits.
func (h *nativeHookState) take(ctx context.Context, s *nativeSession) string {
	h.mu.Lock()
	waiting := h.inbox
	h.inbox = nil
	h.mu.Unlock()
	if len(waiting) == 0 {
		return ""
	}
	var text strings.Builder
	for i, m := range waiting {
		_, _ = h.r.reportMessage(ctx, h.l, m.item, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED)
		m.place(true)
		if i > 0 {
			text.WriteString("\n\n")
		}
		text.WriteString(nativeMessageLead)
		text.WriteString(m.text)
	}
	return text.String()
}

// enqueue puts a message into the inbox. It reports false when the start's hooks ended or when the
// message is not newer than one that waits.
func (h *nativeHookState) enqueue(m *nativeMessage) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	for _, waiting := range h.inbox {
		if m.item <= waiting.item {
			return false
		}
	}
	h.inbox = append(h.inbox, m)
	return true
}

// withdraw removes a message that no hook took. It reports false when a hook took it already.
func (h *nativeHookState) withdraw(m *nativeMessage) bool {
	h.mu.Lock()
	for i, waiting := range h.inbox {
		if waiting == m {
			h.inbox = append(h.inbox[:i:i], h.inbox[i+1:]...)
			h.mu.Unlock()
			m.place(false)
			return true
		}
	}
	h.mu.Unlock()
	return false
}

// admitNativeSteer admits Steer for an interactive start. The message waits in the inbox for a
// hook of the running turn, and the command is done when a hook took it. A message for a turn that
// does not run, or whose turn ended without a hook, stays with the server for its next Prompt. A
// turn that the owner typed takes a message as any other turn (rule 15): the server numbers that
// turn, and it steers only into the turn that it holds as running.
// Attached files are not supported, as for a typed prompt.
func (r *Runner) admitNativeSteer(l *lead, request *linkv1.Steer, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetTurn() == 0 ||
		request.GetItem() <= request.GetTurn() || len(request.GetText()) > steerTextLimit ||
		request.GetText() == "" && len(request.GetAttachments()) == 0 || !validMessageFiles(request.GetAttachments()) {
		return nil, errRunnerCommand
	}
	if len(request.GetAttachments()) != 0 {
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionUnsupported, nil }), nil
	}
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		if !allowed(canStart) {
			return actionExpired, nil
		}
		h := r.hookStateOf(l.id)
		r.mu.Lock()
		s := l.native
		matches := s != nil && h != nil && l.agent == request.GetAgentId()
		running := matches && s.working && l.endReason == 0 && !l.interrupted &&
			(s.turn == nil || s.turn.owned() || s.turn.t.number == request.GetTurn())
		r.mu.Unlock()
		if !matches {
			return refusedAction(ctx, canStart)
		}
		if !running {
			return actionDone, nil
		}
		m := &nativeMessage{item: request.GetItem(), turn: request.GetTurn(), text: request.GetText(), placed: make(chan struct{})}
		if !h.enqueue(m) {
			return refusedAction(ctx, canStart)
		}
		return r.awaitNativeMessage(ctx, l, s, h, m)
	}), nil
}

// awaitNativeMessage waits until a hook took the message, its turn ended, or the start ended.
func (r *Runner) awaitNativeMessage(ctx context.Context, l *lead, s *nativeSession, h *nativeHookState, m *nativeMessage) (linkv1.CommandOutcome, error) {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	for {
		select {
		case <-m.placed:
			if m.taken {
				return actionDone, nil
			}
			return r.reportMessage(ctx, l, m.item, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		case <-ctx.Done():
			if h.withdraw(m) {
				return actionFailed, ctx.Err()
			}
		case <-ticker.C:
			r.mu.Lock()
			ended := l.endReason != 0 || l.interrupted
			running := s.working && !ended
			r.mu.Unlock()
			if !running && h.withdraw(m) {
				if ended {
					return r.reportMessage(ctx, l, m.item, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
				}
				// The turn ended without a hook, as an interrupted turn ends. The server keeps the
				// message for its next Prompt.
				return actionDone, nil
			}
		}
	}
}
