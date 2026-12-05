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
// A message that the server steers into a running turn of the keeper waits in the keeper, ordered by
// its item, once for each item. The hook after a tool call adds what waits to the conversation, and
// the hook at the end of a turn hands it over and lets the turn continue. The input box is not
// touched.
//
// A message is delivered at least once, and a second hand-over says so. The keeper reports a message
// as delivered only when the hook program confirmed that it printed it. A hand-over that ended
// without that receipt leaves the message owed: a later hook of its turn gets it, or the server's
// next Prompt, and that second hand-over begins with a line that says it may be a repeat. A delivery
// report waits a bounded time for space; one that did not go out is sent again by its item before
// the turn's end is reported, so the server never sends a steered item as a prompt.
//
// A message belongs to the turn identity under which it was admitted. Every start and end of a turn
// that a hook shows begins a new identity and hands back what waits, and the server keeps it for its
// next Prompt, as Steer's steer_only asks. A Steer is admitted only for the running turn, and only
// while the identity that it read before its check still holds. The running turn is the keeper's
// turn of the same number, or a turn that the owner typed (rule 15): the server numbers that turn
// and steers only into the turn that it holds as running, and the keeper names it by the identifier
// of its transcript reports.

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

// nativeRepeatLine begins a message that the keeper hands over a second time.
const nativeRepeatLine = "LGTM Studio sent this message before, and it may be a repeat."

// nativeReportWait bounds the wait of a delivery report for space after a hook's receipt, so that
// the hook program ends before its own wait for the keeper.
const nativeReportWait = 5 * time.Second

// nativeMessage is one message in the inbox.
type nativeMessage struct {
	item, epoch uint64
	// open is the turn that ran in the program when the message was admitted.
	open nativeGateTurn
	text string
	// repeat says that a hand-over of the message ended without a receipt.
	repeat bool
	// placed is closed when the message was placed, and outcome says how.
	placed  chan struct{}
	outcome nativePlaced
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

// take removes the messages of the current turn identity for a hook's answer and returns them with
// their text, or nothing. A Stop at the program's cap of continued turns takes nothing. The messages
// are owed until commit or restore.
func (h *nativeHookState) take(s *nativeSession, stop bool) ([]*nativeMessage, string) {
	h.mu.Lock()
	if stop && h.blocks >= nativeStopCap {
		h.mu.Unlock()
		return nil, ""
	}
	var taken, returned []*nativeMessage
	for _, m := range h.inbox {
		if m.epoch == h.epoch {
			taken = append(taken, m)
		} else {
			returned = append(returned, m)
		}
	}
	h.inbox = nil
	for _, m := range taken {
		if h.reserved == nil {
			h.reserved = make(map[uint64]*nativeMessage)
		}
		h.reserved[m.item] = m
	}
	h.mu.Unlock()
	h.returnMessages(returned)
	if len(taken) == 0 {
		return nil, ""
	}
	var text strings.Builder
	for i, m := range taken {
		if i > 0 {
			text.WriteString("\n\n")
		}
		text.WriteString(nativeMessageLead)
		if m.repeat {
			text.WriteString(nativeRepeatLine + "\n\n")
		}
		text.WriteString(m.text)
	}
	return taken, text.String()
}

// commit records the messages that the hook program printed as delivered, counts a Stop's
// hand-over as a continuation, and reports each message as steered within nativeReportWait. A
// report that did not go out is owed: the message's command sends it again, and the turn's end
// waits for it (settleOwed).
func (h *nativeHookState) commit(ctx context.Context, taken []*nativeMessage, stop bool) {
	h.mu.Lock()
	if h.delivered == nil {
		h.delivered = make(map[uint64]bool)
		h.owed = make(map[uint64]bool)
	}
	for _, m := range taken {
		h.delivered[m.item] = true
		h.owed[m.item] = true
		delete(h.reserved, m.item)
	}
	if stop {
		h.blocks++
	}
	h.mu.Unlock()
	wait := h.r.opts.nativeReportWait
	if wait <= 0 {
		wait = nativeReportWait
	}
	bounded, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for _, m := range taken {
		if h.reportSteered(bounded, m.item) == nil {
			h.settled(m.item)
		}
		m.place(nativeTaken)
	}
}

// restore puts back messages whose hand-over ended without a receipt. They are marked as possible
// repeats and wait for the next hook of their turn identity, or leave with it.
func (h *nativeHookState) restore(taken []*nativeMessage) {
	h.mu.Lock()
	for _, m := range taken {
		delete(h.reserved, m.item)
		m.repeat = true
	}
	if h.closed {
		h.mu.Unlock()
		for _, m := range taken {
			m.place(nativeEnded)
		}
		return
	}
	var returned []*nativeMessage
	for _, m := range taken {
		if m.epoch == h.epoch {
			h.insertLocked(m)
		} else {
			returned = append(returned, m)
		}
	}
	h.mu.Unlock()
	h.returnMessages(returned)
}

// turnChanged begins a new turn identity and hands back every waiting message. A new prompt also
// resets the count of continued turns.
func (h *nativeHookState) turnChanged(prompt bool) {
	h.mu.Lock()
	h.epoch++
	if prompt {
		h.blocks = 0
	}
	waiting := h.inbox
	h.inbox = nil
	h.mu.Unlock()
	h.returnMessages(waiting)
}

// returnMessages hands messages back to the server, which keeps each for its next Prompt. A message
// whose hand-over ended without a receipt makes that Prompt say that it may be a repeat.
func (h *nativeHookState) returnMessages(messages []*nativeMessage) {
	h.mu.Lock()
	for _, m := range messages {
		if m.repeat {
			if h.repeated == nil {
				h.repeated = make(map[uint64]bool)
			}
			h.repeated[m.item] = true
		}
	}
	h.mu.Unlock()
	for _, m := range messages {
		m.place(nativeReturned)
	}
}

// markRepeated says that a delivery of the item may have reached the program without a sign that
// the program used it, so the item's next Prompt says that it may be a repeat.
func (h *nativeHookState) markRepeated(item uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.repeated == nil {
		h.repeated = make(map[uint64]bool)
	}
	h.repeated[item] = true
}

// promptText returns the text that the keeper types for the Prompt of an item: the item's text,
// preceded by the repeat line when a hand-over of the item ended without a receipt.
func (h *nativeHookState) promptText(item uint64, text string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.repeated[item] {
		return text
	}
	delete(h.repeated, item)
	return nativeRepeatLine + "\n\n" + text
}

// reportSteered reports one message as steered.
func (h *nativeHookState) reportSteered(ctx context.Context, item uint64) error {
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_MessageDelivered{
		MessageDelivered: &linkv1.MessageDelivered{AgentId: h.l.agent, StartId: h.l.id, RunId: h.l.run, Item: item,
			Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED},
	}}
	if fault := h.r.opts.nativeReportFault; fault != nil {
		if err := fault(ctx, event); err != nil {
			return err
		}
	}
	_, err := h.r.emit(ctx, event)
	return err
}

// settled records that an item's delivery report went out, and isOwed whether it has not.
func (h *nativeHookState) settled(item uint64) {
	h.mu.Lock()
	delete(h.owed, item)
	h.mu.Unlock()
}

func (h *nativeHookState) isOwed(item uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.owed[item]
}

// settleOwed sends the delivery reports that did not go out, before the end of a turn is reported.
// Each waits for space as the report of the turn's end does. A report that the link refuses is not
// tried again here: the link then refuses the turn's end too, and the agent ends.
func (h *nativeHookState) settleOwed() {
	h.mu.Lock()
	owed := make([]uint64, 0, len(h.owed))
	for item := range h.owed {
		owed = append(owed, item)
	}
	h.mu.Unlock()
	slices.Sort(owed)
	for _, item := range owed {
		if h.isOwed(item) && h.reportSteered(h.r.ctx, item) == nil {
			h.settled(item)
		}
	}
}

// enqueue puts a message into the inbox in the order of items and returns the message that its
// command waits for: the one already waiting for the same item, or this one. It returns nil when
// the start's hooks ended or the turn identity changed since the message's check, and delivered
// when a hook took the item already.
func (h *nativeHookState) enqueue(m *nativeMessage) (waiting *nativeMessage, delivered bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.delivered[m.item] {
		return nil, true
	}
	if h.closed || m.epoch != h.epoch {
		return nil, false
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
			if outcome == nativeReturned {
				h.returnMessages([]*nativeMessage{m})
			} else {
				m.place(outcome)
			}
			return true
		}
	}
	h.mu.Unlock()
	return false
}

// turnIdentity returns the current turn identity.
func (h *nativeHookState) turnIdentity() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.epoch
}

// admitNativeSteer admits Steer for an interactive start. The message waits in the inbox for a
// hook of the running turn, and the command is done when a hook took it. A message for a turn that
// does not run, or whose turn ended without a hook, stays with the server for its next Prompt. A
// turn that the owner typed takes a message as any other turn (rule 15): the server numbers that
// turn, and it steers only into the turn that it holds as running.
// A message that a hook took already is not handed over again. Attached files are not supported, as for a typed prompt.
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
		if h == nil {
			return refusedAction(ctx, canStart)
		}
		// The identity is read before the check, so that a turn change after the check refuses
		// the enqueue.
		epoch := h.turnIdentity()
		r.mu.Lock()
		s := l.native
		matches := s != nil && l.agent == request.GetAgentId()
		var open nativeGateTurn
		if matches {
			open = s.gateTurnLocked()
		}
		running := matches && l.endReason == 0 && !l.interrupted && open.takes(request.GetTurn())
		r.mu.Unlock()
		if !matches {
			return refusedAction(ctx, canStart)
		}
		if pause := r.opts.nativeSteerChecked; pause != nil {
			pause()
		}
		m := &nativeMessage{item: request.GetItem(), epoch: epoch, open: open, text: request.GetText(), placed: make(chan struct{})}
		if !running {
			if h.isDelivered(m.item) {
				return r.awaitNativeReport(ctx, h, m.item)
			}
			return actionDone, nil
		}
		waiting, delivered := h.enqueue(m)
		switch {
		case delivered:
			return r.awaitNativeReport(ctx, h, m.item)
		case waiting == nil:
			// The turn changed after the check, or the start's hooks ended. The server keeps the
			// message for its next Prompt.
			return actionDone, nil
		}
		return r.awaitNativeMessage(ctx, l, s, h, waiting)
	}), nil
}

// isDelivered reports whether a hook took an item.
func (h *nativeHookState) isDelivered(item uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.delivered[item]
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
				return r.awaitNativeReport(ctx, h, m.item)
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
			running := !ended && s.gateTurnLocked() == m.open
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

// awaitNativeReport waits until a delivered message's report went out. A report that did not go
// out at the hook's receipt is sent again by its item before the end of its turn (settleOwed), so
// that it precedes that end. When the start's hooks ended first, the command sends it once more.
func (r *Runner) awaitNativeReport(ctx context.Context, h *nativeHookState, item uint64) (linkv1.CommandOutcome, error) {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	for {
		if !h.isOwed(item) {
			return actionDone, nil
		}
		h.mu.Lock()
		closed := h.closed
		h.mu.Unlock()
		if closed {
			if h.reportSteered(ctx, item) != nil {
				return actionFailed, nil
			}
			h.settled(item)
			return actionDone, nil
		}
		select {
		case <-ctx.Done():
			return actionFailed, ctx.Err()
		case <-ticker.C:
		}
	}
}
