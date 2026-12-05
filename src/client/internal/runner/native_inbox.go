package runner

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The inbox of an interactive start (rules 11 and 13 of
// docs/specs/2026-12-04-interactive-parity-design.md).
//
// A message that the server steers into a running turn waits in the keeper, ordered by its item,
// once for each item. The hook after a tool call adds what waits to the conversation, and the hook
// at the end of a turn hands it over and lets the turn continue. The input box is not touched.
//
// A message counts as delivered only when the hook program confirmed that it printed it. Until then
// it is owed: a later hook of its turn gets it, or the server's next Prompt. The keeper reports a
// delivered message as steered before the hook program ends, so its report precedes the turn's end.
// A report that fails is sent again by its item, and the text is not handed over again.
//
// A message never waits for an idle program here. While the program is idle the server sends a
// Prompt, which the keeper types through the one path that types a prompt (typePrompt). A message
// belongs to the turn that ran when it came: when that turn ends, or another begins, the message
// leaves the inbox, and the server keeps it for its next Prompt, as Steer's steer_only asks.

// nativePlaced says what became of a message.
type nativePlaced int

const (
	// nativeTaken: a hook handed the message to the program.
	nativeTaken nativePlaced = iota + 1
	// nativeReturned: its turn ended without it, and the server keeps it.
	nativeReturned
	// nativeEnded: the start ended.
	nativeEnded
)

// nativeMessage is one message in the inbox.
type nativeMessage struct {
	item, turn uint64
	text       string
	// placed is closed when the message was placed, and outcome says how. owed says that its
	// delivery report failed and is sent again.
	placed  chan struct{}
	outcome nativePlaced
	owed    bool
	once    sync.Once
}

// place settles the message once.
func (m *nativeMessage) place(outcome nativePlaced) {
	m.once.Do(func() {
		m.outcome = outcome
		close(m.placed)
	})
}

// nativeMessageLead introduces a message that a hook adds to the conversation.
const nativeMessageLead = "A message arrived during this turn:\n\n"

// take removes the messages of the running turn for a hook's answer and returns them with their
// text, or nothing. A message of another turn is handed back. A Stop at the program's cap of
// continued turns takes nothing, and a Stop that takes something counts as one more continuation.
// The messages are owed until commit or restore.
func (h *nativeHookState) take(s *nativeSession, stop bool) ([]*nativeMessage, string) {
	r := h.r
	r.mu.Lock()
	working, current := s.working, uint64(0)
	if s.turn != nil {
		current = s.turn.t.number
	}
	r.mu.Unlock()
	h.mu.Lock()
	if stop && h.blocks >= nativeStopCap {
		h.mu.Unlock()
		return nil, ""
	}
	var taken, returned []*nativeMessage
	for _, m := range h.inbox {
		if working && (current == 0 || m.turn == current) {
			taken = append(taken, m)
		} else {
			returned = append(returned, m)
		}
	}
	h.inbox = nil
	if stop && len(taken) > 0 {
		h.blocks++
	}
	for _, m := range taken {
		if h.reserved == nil {
			h.reserved = make(map[uint64]*nativeMessage)
		}
		h.reserved[m.item] = m
	}
	h.mu.Unlock()
	for _, m := range returned {
		m.place(nativeReturned)
	}
	if len(taken) == 0 {
		return nil, ""
	}
	var text strings.Builder
	for i, m := range taken {
		if i > 0 {
			text.WriteString("\n\n")
		}
		text.WriteString(nativeMessageLead)
		text.WriteString(m.text)
	}
	return taken, text.String()
}

// commit records the messages that the hook program printed as delivered and reports each as
// steered. A report that fails is owed, and the message's command sends it again.
func (h *nativeHookState) commit(ctx context.Context, taken []*nativeMessage) {
	h.mu.Lock()
	if h.delivered == nil {
		h.delivered = make(map[uint64]bool)
	}
	for _, m := range taken {
		h.delivered[m.item] = true
		delete(h.reserved, m.item)
	}
	h.mu.Unlock()
	for _, m := range taken {
		m.owed = h.reportSteered(ctx, m.item) != nil
		m.place(nativeTaken)
	}
}

// restore puts back messages that no hook program printed. They wait for the next hook of their
// turn, or leave with it.
func (h *nativeHookState) restore(taken []*nativeMessage) {
	h.mu.Lock()
	for _, m := range taken {
		delete(h.reserved, m.item)
	}
	if h.closed {
		h.mu.Unlock()
		for _, m := range taken {
			m.place(nativeEnded)
		}
		return
	}
	for _, m := range taken {
		h.insertLocked(m)
	}
	h.mu.Unlock()
}

// handBack returns every waiting message to the server, which keeps it for its next Prompt.
func (h *nativeHookState) handBack() {
	h.mu.Lock()
	waiting := h.inbox
	h.inbox = nil
	h.mu.Unlock()
	for _, m := range waiting {
		m.place(nativeReturned)
	}
}

// reportSteered reports one message as steered.
func (h *nativeHookState) reportSteered(ctx context.Context, item uint64) error {
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_MessageDelivered{
		MessageDelivered: &linkv1.MessageDelivered{AgentId: h.l.agent, StartId: h.l.id, RunId: h.l.run, Item: item,
			Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED},
	}}
	if fault := h.r.opts.nativeReportFault; fault != nil {
		if err := fault(event); err != nil {
			return err
		}
	}
	_, err := h.r.emit(ctx, event)
	return err
}

// enqueue puts a message into the inbox in the order of items and returns the message that its
// command waits for: the one already waiting for the same item, or this one. It returns nil when
// the start's hooks ended, and delivered when a hook took the item already.
func (h *nativeHookState) enqueue(m *nativeMessage) (waiting *nativeMessage, delivered bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, false
	}
	if h.delivered[m.item] {
		return nil, true
	}
	if other := h.reserved[m.item]; other != nil {
		return other, false
	}
	for _, other := range h.inbox {
		if other.item == m.item {
			return other, false
		}
	}
	h.insertLocked(m)
	return m, false
}

// insertLocked inserts a message in the order of items, once. nativeHookState.mu.
func (h *nativeHookState) insertLocked(m *nativeMessage) {
	at := len(h.inbox)
	for i, other := range h.inbox {
		if other == m {
			return
		}
		if other.item > m.item && at == len(h.inbox) {
			at = i
		}
	}
	h.inbox = slices.Insert(h.inbox, at, m)
}

// withdraw removes a message that no hook took. It reports false when a hook took it already.
func (h *nativeHookState) withdraw(m *nativeMessage, outcome nativePlaced) bool {
	h.mu.Lock()
	for i, waiting := range h.inbox {
		if waiting == m {
			h.inbox = append(h.inbox[:i:i], h.inbox[i+1:]...)
			h.mu.Unlock()
			m.place(outcome)
			return true
		}
	}
	h.mu.Unlock()
	return false
}

// admitNativeSteer admits Steer for an interactive start. The message waits in the inbox for a
// hook of the running turn, and the command is done when a hook took it. A message for a turn that
// does not run, or whose turn ended without a hook, stays with the server for its next Prompt.
// A message that a hook took already is reported as steered again and not handed over again.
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
			(s.turn == nil || s.turn.t.number == request.GetTurn())
		r.mu.Unlock()
		if !matches {
			return refusedAction(ctx, canStart)
		}
		m := &nativeMessage{item: request.GetItem(), turn: request.GetTurn(), text: request.GetText(), placed: make(chan struct{})}
		waiting, delivered := h.enqueue(m)
		switch {
		case delivered:
			return r.awaitNativeReport(ctx, h, m.item)
		case !running:
			if waiting == m {
				h.withdraw(m, nativeReturned)
			}
			return actionDone, nil
		case waiting == nil:
			return refusedAction(ctx, canStart)
		}
		return r.awaitNativeMessage(ctx, l, s, h, waiting)
	}), nil
}

// awaitNativeMessage waits until a hook took the message, its turn ended, or the start ended.
func (r *Runner) awaitNativeMessage(ctx context.Context, l *lead, s *nativeSession, h *nativeHookState, m *nativeMessage) (linkv1.CommandOutcome, error) {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	// cancelled stops waiting for the command's end once a hook holds the message, which it then
	// commits or restores.
	cancelled := ctx.Done()
	for {
		select {
		case <-m.placed:
			switch m.outcome {
			case nativeTaken:
				if m.owed {
					return r.awaitNativeReport(ctx, h, m.item)
				}
				return actionDone, nil
			case nativeReturned:
				return actionDone, nil
			}
			return r.reportMessage(ctx, l, m.item, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		case <-cancelled:
			if h.withdraw(m, nativeReturned) {
				return actionFailed, ctx.Err()
			}
			cancelled = nil
		case <-ticker.C:
			if ctx.Err() != nil && h.withdraw(m, nativeReturned) {
				return actionFailed, ctx.Err()
			}
			r.mu.Lock()
			ended := l.endReason != 0 || l.interrupted
			running := s.working && !ended && (s.turn == nil || s.turn.t.number == m.turn)
			r.mu.Unlock()
			switch {
			case running:
			case ended:
				h.withdraw(m, nativeEnded)
			default:
				// The turn ended without a hook, as an interrupted turn ends. The server keeps the
				// message for its next Prompt.
				h.withdraw(m, nativeReturned)
			}
		}
	}
}

// awaitNativeReport reports a delivered message as steered until the report goes out.
func (r *Runner) awaitNativeReport(ctx context.Context, h *nativeHookState, item uint64) (linkv1.CommandOutcome, error) {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	for {
		if h.reportSteered(ctx, item) == nil {
			return actionDone, nil
		}
		select {
		case <-ctx.Done():
			return actionFailed, ctx.Err()
		case <-ticker.C:
		}
	}
}
