package runner

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// acpCapabilities are what an adapter advertised in its answer to initialize.
type acpCapabilities struct {
	// Steering is _meta.steering.supported: the adapter offers the method _session/steering.
	Steering bool
	// Resume is agentCapabilities.sessionCapabilities.resume: the adapter offers session/resume.
	Resume bool
	// Load is agentCapabilities.loadSession: the adapter offers session/load.
	Load bool
}

const (
	// acpSteerMethod puts a message into the running turn of the pinned adapter.
	acpSteerMethod = "_session/steering"
	// steerTextLimit is the largest message of a Steer in bytes: a message of 32768 bytes and 128
	// bytes of the server's line of a possible repeat on top, as one input.
	steerTextLimit = 32768 + 128
	// steerAnswerLimit bounds the wait for the adapter's answer to one steering call.
	// The terminal report of the running turn waits for that answer.
	steerAnswerLimit = 30 * time.Second
)

// acpSteerOutcome is how the adapter answered one steering call.
type acpSteerOutcome uint8

const (
	// steerRefused means that the message was not put into the turn: the adapter refused the call,
	// answered with an error, or the request was not written.
	steerRefused acpSteerOutcome = iota
	// steerInjected means that the message entered the running turn.
	steerInjected
	// steerPromptRequired means that no turn runs and the message was left unwritten.
	steerPromptRequired
	// steerUnanswered means that the call was written and no answer arrived.
	steerUnanswered
)

// acpSteerCall is one steering request that waits for its answer beside a running prompt.
type acpSteerCall struct {
	id    uint64
	reply chan acpSteerReply
}

func (c *acpSteerCall) number() uint64 {
	if c == nil {
		return 0
	}
	return c.id
}

// acpSteerReply is the answer to a steering call: an error code, or the outcome of its result.
type acpSteerReply struct {
	code    int
	outcome string
}

func (r *acpSteerReply) read(d *acpDecoder, key string) error {
	if key == "error" {
		r.code = -32603
		return acpReadFields(d, 1, func(key string) (bool, error) {
			if key != "code" {
				return false, nil
			}
			return true, acpReadScalar(d, 2, func(raw []byte) error {
				var code int
				if json.Unmarshal(raw, &code) == nil && code != 0 {
					r.code = code
				}
				return nil
			})
		})
	}
	return acpReadFields(d, 1, func(key string) (bool, error) {
		if key != "outcome" {
			return false, nil
		}
		return true, d.discriminator(&r.outcome, 32)
	})
}

// steer asks the adapter to put the message's blocks into the running turn. With the option
// idleBehavior set to promptRequired, an adapter whose turn has ended leaves them unwritten and says so.
func (s *acpSession) steer(ctx context.Context, blocks []map[string]string) acpSteerOutcome {
	if s.checkModelPolicy() != nil {
		return steerRefused
	}
	if !s.capabilities.Steering {
		return steerRefused
	}
	call := &acpSteerCall{reply: make(chan acpSteerReply, 1)}
	defer s.clearSteer(call)
	err := s.withWriter(ctx, func() error {
		s.mu.Lock()
		select {
		case <-s.done:
			s.mu.Unlock()
			return acpSetupFailed
		default:
		}
		if s.steering != nil {
			s.mu.Unlock()
			return acpSetupFailed
		}
		s.next++
		call.id = s.next
		s.steering = call
		s.mu.Unlock()
		return s.write(ctx, acpRequest{Version: "2.0", ID: call.id, Method: acpSteerMethod, Params: map[string]any{
			"sessionId": s.id,
			"prompt":    blocks,
			"_meta":     map[string]any{"steering": map[string]string{"idleBehavior": "promptRequired"}},
		}})
	})
	if err != nil {
		return steerRefused
	}
	timer := time.NewTimer(steerAnswerLimit)
	defer timer.Stop()
	select {
	case reply := <-call.reply:
		switch {
		case reply.code != 0:
			return steerRefused
		case reply.outcome == "injected":
			return steerInjected
		case reply.outcome == "promptRequired":
			return steerPromptRequired
		default:
			// Another outcome, such as a turn that the adapter began by itself, cannot be followed.
			return steerUnanswered
		}
	case <-s.done:
		return steerUnanswered
	case <-timer.C:
		return steerUnanswered
	case <-ctx.Done():
		return steerUnanswered
	}
}

func (s *acpSession) clearSteer(call *acpSteerCall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.steering == call {
		s.steering = nil
	}
}

// steerCall returns the steering call that waits for its answer, or nil.
func (s *acpSession) steerCall() *acpSteerCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.steering
}

// answerSteer delivers a reply that answers the waiting steering call. The session reader calls it
// for every reply, and it reports false when the reply belongs to another request.
func (s *acpSession) answerSteer(call *acpSteerCall, id json.RawMessage, reply acpSteerReply) bool {
	if call == nil || !acpReplyID(id, call.id) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.steering == call {
		s.steering = nil
		call.reply <- reply
	}
	return true
}

// steerLane orders the messages of one lead in the order of their items. Runner.mu guards it.
type steerLane struct {
	// tail is closed when the last admitted message has its place.
	tail <-chan struct{}
	// waiting holds the admitted messages that have no place yet.
	waiting []*steerMessage
}

// steerMessage is one message of a Steer. It has its place once it was steered into a turn, began a
// turn, or was withheld.
type steerMessage struct {
	turn, item uint64
	text       string
	steerOnly  bool
	// files are the message's attached files, or nil (attachments.go).
	files    *messageFiles
	previous <-chan struct{}
	placed   chan struct{}
	// cancelled records a cancellation of the message's own turn before the turn existed.
	cancelled bool
}

// Steer tries to put a message into the running turn. Legacy commands may open a new turn.
func (r *Runner) Steer(ctx context.Context, request *linkv1.Steer, canStart func() bool) (linkv1.CommandOutcome, error) {
	run, err := r.admitSteer(request, canStart)
	if err != nil {
		return actionFailed, err
	}
	return run(ctx)
}

func (r *Runner) admitSteer(request *linkv1.Steer, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetTurn() == 0 ||
		request.GetItem() <= request.GetTurn() || len(request.GetText()) > steerTextLimit ||
		request.GetText() == "" && len(request.GetAttachments()) == 0 || !validMessageFiles(request.GetAttachments()) {
		return nil, errRunnerCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, errRunnerStopping
	}
	l := r.leads[request.StartId]
	if l == nil || l.agent != request.AgentId || l.session == nil || l.turn == nil ||
		l.session.setup.globalChat && len(request.GetAttachments()) != 0 ||
		!request.GetSteerOnly() && request.Item <= l.latest {
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			return refusedAction(ctx, canStart)
		}), nil
	}
	lane := &l.session.messages
	for _, waiting := range lane.waiting {
		if request.Item <= waiting.item {
			return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
				return refusedAction(ctx, canStart)
			}), nil
		}
	}
	m := &steerMessage{
		turn: request.Turn, item: request.Item, text: request.Text, steerOnly: request.GetSteerOnly(),
		files:    r.messageFilesOf(request.GetAgentId(), request.GetItem(), request.GetAttachments()),
		previous: lane.tail, placed: make(chan struct{}),
	}
	lane.tail = m.placed
	lane.waiting = append(lane.waiting, m)
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		return r.runSteer(ctx, l, m, canStart)
	}), nil
}

func (r *Runner) runSteer(ctx context.Context, l *lead, m *steerMessage, canStart func() bool) (linkv1.CommandOutcome, error) {
	if m.previous != nil {
		select {
		case <-m.previous:
		case <-ctx.Done():
			r.abandonMessage(l, m)
			return actionFailed, ctx.Err()
		}
	}
	if !allowed(canStart) {
		r.abandonMessage(l, m)
		return actionExpired, nil
	}
	steering := true
	for {
		r.mu.Lock()
		if m.cancelled || l.endReason != 0 || l.interrupted {
			r.placeMessageLocked(l, m)
			r.mu.Unlock()
			return r.reportMessage(ctx, l, m.item, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		}
		host := l.turn
		if steering && host.number == m.turn && steerableTurn(host) && l.session.capabilities.Steering {
			host.steering++
			r.mu.Unlock()
			outcome, err, done := r.steerTurn(ctx, l, host, m)
			if done {
				return outcome, err
			}
			steering = false
			continue
		}
		if m.steerOnly {
			// The server holds the message and selects a Prompt after it applies TurnEnded.
			r.placeMessageLocked(l, m)
			r.mu.Unlock()
			return actionDone, nil
		}
		if !host.finished {
			// A harness without steering, or a turn that is not the named one, holds the message
			// until the turn has its terminal report.
			wait := host.numbered
			r.mu.Unlock()
			select {
			case <-wait:
			case <-ctx.Done():
				r.abandonMessage(l, m)
				return actionFailed, ctx.Err()
			}
			continue
		}
		return r.beginMessageTurn(ctx, l, m, canStart)
	}
}

// steerableTurn reports whether a steering call can still reach the turn. Runner.mu is held.
func steerableTurn(t *runnerTurn) bool {
	return t.writing && !t.finished && t.report == nil && !t.replied && !t.withheld && t.cancel == nil
}

// steerTurn calls the steering method for a message while the host turn holds its terminal report.
// It reports done when the message has its place.
func (r *Runner) steerTurn(ctx context.Context, l *lead, host *runnerTurn, m *steerMessage) (linkv1.CommandOutcome, error, bool) {
	blocks, err := promptBlocks(m.text, m.files)
	if err != nil {
		// A file that changed after its fetch keeps the message from the agent. The server gives the
		// message its note from the failed outcome.
		r.mu.Lock()
		r.placeMessageLocked(l, m)
		r.mu.Unlock()
		r.steerFinished(host)
		return actionFailed, nil, true
	}
	outcome := l.session.steer(ctx, blocks)
	switch outcome {
	case steerInjected:
		r.mu.Lock()
		r.placeMessageLocked(l, m)
		r.mu.Unlock()
		// The report is numbered before the host's terminal report, which waits for this call.
		result, err := r.reportMessage(ctx, l, m.item, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED)
		r.steerFinished(host)
		return result, err, true
	case steerUnanswered:
		r.steerFinished(host)
		if ctx.Err() != nil {
			r.abandonMessage(l, m)
			return actionFailed, ctx.Err(), true
		}
		r.mu.Lock()
		r.placeMessageLocked(l, m)
		r.mu.Unlock()
		// The message may have entered the turn, so it is never written a second time.
		result, err := r.reportMessage(ctx, l, m.item, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		return result, err, true
	default:
		r.steerFinished(host)
		return 0, nil, false
	}
}

// steerFinished lets the host turn number its terminal report once no steering call waits.
func (r *Runner) steerFinished(host *runnerTurn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	host.steering--
	if host.steering == 0 && host.steerIdle != nil {
		close(host.steerIdle)
		host.steerIdle = nil
	}
}

// waitSteers holds the terminal report of a turn until every steering call into it has its answer
// and its report. The adapter has answered the turn's prompt.
func (r *Runner) waitSteers(t *runnerTurn) {
	r.mu.Lock()
	t.replied = true
	var idle chan struct{}
	if t.steering > 0 {
		idle = make(chan struct{})
		t.steerIdle = idle
	}
	r.mu.Unlock()
	if idle != nil {
		<-idle
	}
}

// beginMessageTurn writes a message as an ordinary prompt. Its item begins a new turn. The report
// that says so follows the write, because BEGAN_TURN names a message that the agent received. It is
// numbered after the previous turn's terminal report and before any output of the new turn.
// Runner.mu is held, and the running turn has its terminal report.
func (r *Runner) beginMessageTurn(ctx context.Context, l *lead, m *steerMessage, canStart func() bool) (linkv1.CommandOutcome, error) {
	if !allowed(canStart) {
		// The server gives an expired message its note, so the runner neither writes nor reports it.
		r.placeMessageLocked(l, m)
		r.mu.Unlock()
		return actionExpired, nil
	}
	t := newRunnerTurn(m.item)
	t.previous = l.turn.numbered
	t.message, t.delivered = m, make(chan struct{})
	t.files = m.files
	l.turn, l.latest = t, max(l.latest, t.number)
	r.mu.Unlock()
	// The prompt checks the deadline again just before its first byte.
	return r.runPrompt(ctx, l, t, m.text, canStart)
}

// announceMessage reports how the message that begins turn t reached the agent once its write
// ended, and then lets the turn's output, its terminal report and the next message go on. A
// written message began the turn. A message that the agent's end, a stop or the cancellation of
// its own turn kept from the agent was withheld. An expired or failed write reports nothing, and
// the server gives the message its note from the command's outcome.
func (r *Runner) announceMessage(ctx context.Context, l *lead, t *runnerTurn, err error, partial bool, job *releaseJob) (linkv1.CommandOutcome, error) {
	var delivery linkv1.MessageDeliveryOutcome
	r.mu.Lock()
	switch {
	case err == nil:
		delivery = linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN
	case ctx.Err() != nil || errors.Is(err, errPromptExpired):
	case partial || l.endReason != 0 || l.interrupted || t.withheld:
		delivery = linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD
	}
	r.mu.Unlock()

	result, reportErr := actionFailed, error(nil)
	switch {
	case delivery != linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_UNSPECIFIED:
		result, reportErr = r.reportMessage(ctx, l, t.number, delivery)
	case errors.Is(err, errPromptExpired):
		result = actionExpired
	}
	r.mu.Lock()
	if reportErr != nil && err == nil && l.endReason == 0 {
		// The agent received a message that the server cannot learn of, so the agent ends.
		r.signalEndLocked(l, reasonOther, true)
		if !l.preparing {
			r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
		}
	}
	r.settleMessageLocked(l, t)
	r.mu.Unlock()
	if partial && reportErr == nil {
		return actionDone, waitRelease(ctx, job)
	}
	return result, reportErr
}

// settleMessageLocked gives the message that begins turn t its place and releases the turn's
// output. It does nothing for a turn without a message and for a settled one.
func (r *Runner) settleMessageLocked(l *lead, t *runnerTurn) {
	if t.delivered == nil {
		return
	}
	if t.message != nil {
		r.placeMessageLocked(l, t.message)
	}
	select {
	case <-t.delivered:
	default:
		close(t.delivered)
	}
}

func (r *Runner) reportMessage(ctx context.Context, l *lead, item uint64, outcome linkv1.MessageDeliveryOutcome) (linkv1.CommandOutcome, error) {
	_, err := r.emit(ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_MessageDelivered{
		MessageDelivered: &linkv1.MessageDelivered{AgentId: l.agent, StartId: l.id, RunId: l.run, Item: item, Outcome: outcome},
	}})
	if err != nil {
		return actionFailed, err
	}
	return actionDone, nil
}

// placeMessageLocked removes the message from its lane and lets the next message act.
func (r *Runner) placeMessageLocked(l *lead, m *steerMessage) {
	select {
	case <-m.placed:
		return
	default:
	}
	lane := &l.session.messages
	for i, waiting := range lane.waiting {
		if waiting == m {
			lane.waiting = append(lane.waiting[:i:i], lane.waiting[i+1:]...)
			break
		}
	}
	close(m.placed)
}

// abandonMessage gives up a message whose command ended, keeping the order of later messages.
func (r *Runner) abandonMessage(l *lead, m *steerMessage) {
	go func() {
		if m.previous != nil {
			<-m.previous
		}
		r.mu.Lock()
		r.placeMessageLocked(l, m)
		r.mu.Unlock()
	}()
}

// cancelWaitingMessageLocked withholds a message whose own turn the server cancels before the
// runner began it. It returns the message's place, or nil when no waiting message has the item.
func (r *Runner) cancelWaitingMessageLocked(l *lead, item uint64) <-chan struct{} {
	if l.session == nil {
		return nil
	}
	for _, m := range l.session.messages.waiting {
		if m.item == item {
			m.cancelled = true
			return m.placed
		}
	}
	return nil
}
