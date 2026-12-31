package agents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const cancelGrace = 10 * time.Second

var (
	errPromptExpired  = errors.New("The agent prompt expired.")
	errPromptWithheld = errors.New("The agent prompt was withheld.")
)

type runnerTurn struct {
	number uint64
	chat   *projectChatTurn
	// closing is the request for a closing report that the turn's prompt asks, or "". The runner
	// returns it with the report of the turn, because the agent cannot name it.
	closing string
	// initial marks the first turn of a start, which StartAgent.opening_turn numbers.
	initial  bool
	previous <-chan struct{}
	writing  bool
	partial  bool
	withheld bool
	finished bool
	observed chan struct{}
	proof    chan error
	report   *linkv1.Event
	numbered chan struct{}
	err      error
	cancel   *cancelDelivery

	// replied records that the adapter answered the turn's prompt.
	replied bool
	// message holds the lane place of a legacy Steer that begins this turn.
	message *steerMessage
	// delivered is closed when the queued message's delivery report is buffered, or when no report
	// will follow. The turn's output and terminal report wait for it.
	delivered chan struct{}
	// beganOnly marks the prompt of a message that the server sent to an idle agent with no
	// dispatch order and no waiting row. Its receipt says only that it began its turn: a prompt
	// that never reached the agent reports nothing, and the server gives its message the note of
	// the command's outcome. A cancellation of such an unwritten prompt does not wait for it.
	beganOnly bool
	// steering counts the steering calls into this turn that have no report yet. The turn's
	// terminal report waits for them, so that a steered message is numbered inside its turn.
	steering  int
	steerIdle chan struct{}

	// usage is the tokens of the turn's models, which its terminal report carries (usage.go).
	usage []*linkv1.TurnModelUsage
	// files are the attached files of the message that the turn writes, or nil (attachments.go).
	files *messageFiles
}

type cancelDelivery struct {
	done chan struct{}
	err  error
}

func newRunnerTurn(number uint64) *runnerTurn {
	return &runnerTurn{number: number, observed: make(chan struct{}), proof: make(chan error, 1), numbered: make(chan struct{})}
}

// Prompt admits one exact turn on an idle session.
func (r *Runner) Prompt(ctx context.Context, request *linkv1.Prompt, canStart func() bool) (linkv1.CommandOutcome, error) {
	run, err := r.admitPrompt(request, canStart)
	if err != nil {
		return actionFailed, err
	}
	return run(ctx)
}

func (r *Runner) admitPrompt(request *linkv1.Prompt, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetTurn() == 0 {
		return nil, errRunnerCommand
	}
	if !validMessageFiles(request.GetAttachments()) {
		return nil, errRunnerCommand
	}
	files := r.messageFilesOf(request.GetAgentId(), request.GetTurn(), request.GetAttachments())
	return r.admitTurnWith(request.GetAgentId(), request.GetStartId(), request.GetTurn(), request.GetDispatchOrder(), true, func(*acpSession) string {
		return request.GetText()
	}, files, request.GetClosingRequestId(), canStart)
}

// admitTurn admits one exact turn on an idle session, whose prompt text writes. A text of "" says
// that the harness has no such prompt, and the command is unsupported.
func (r *Runner) admitTurn(agent, start string, turn uint64, text func(*acpSession) string, canStart func() bool) (action, error) {
	return r.admitTurnWith(agent, start, turn, 0, false, text, nil, "", canStart)
}

// admitTurnWith is admitTurn for a message with attached files. With files, the text may be "". The
// prompt of a message reports on its receipt that it began its turn (announceMessage), also one
// with no dispatch order that the server sent to an idle agent with no waiting row (Delivery
// receipt, rule 5).
func (r *Runner) admitTurnWith(agent, start string, turn, dispatchOrder uint64, message bool, text func(*acpSession) string, files *messageFiles, closing string, canStart func() bool) (action, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, errRunnerStopping
	}
	l := r.leads[start]
	if l == nil || l.agent != agent || l.preparing || l.agyRestarting || l.session == nil ||
		l.session.setup.globalChat && files != nil ||
		l.endReason != 0 || !l.turn.finished && l.turn.report == nil || turn == l.turn.number ||
		dispatchOrder == 0 && turn <= l.latest || dispatchOrder != 0 && dispatchOrder <= l.dispatchOrder {
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			return refusedAction(ctx, canStart)
		}), nil
	}
	prompt := text(l.session)
	if prompt == "" && files == nil {
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionUnsupported, nil }), nil
	}

	previous := l.turn
	t := newRunnerTurn(turn)
	t.previous = previous.numbered
	t.files, t.closing = files, closing
	if message {
		t.delivered = make(chan struct{})
		t.beganOnly = dispatchOrder == 0
	}
	l.turn, l.latest = t, max(l.latest, t.number)
	l.dispatchOrder = max(l.dispatchOrder, dispatchOrder)
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		return r.runPrompt(ctx, l, t, prompt, canStart)
	}), nil
}

func (r *Runner) runPrompt(ctx context.Context, l *lead, t *runnerTurn, text string, canStart func() bool) (linkv1.CommandOutcome, error) {
	select {
	case <-ctx.Done():
		r.finishUnwritten(l, t, ctx.Err())
		r.mu.Lock()
		r.settleMessageLocked(l, t)
		r.mu.Unlock()
		return actionFailed, ctx.Err()
	case <-t.previous:
	}
	var reply <-chan linkv1.TurnOutcome
	r.mu.Lock()
	session := l.session
	r.mu.Unlock()
	err := r.refreshAntigravityBeforePrompt(ctx, l, session)
	if err == nil {
		r.mu.Lock()
		session = l.session
		r.mu.Unlock()
		reply, err = r.writePrompt(ctx, l, t, session, text, canStart)
	}
	r.mu.Lock()
	partial := t.partial
	// A checkout that was replaced since the last turn refuses the prompt before its first byte.
	// The agent then ends with that reason, which closes issue 1815.
	reason := linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
	if !t.writing {
		switch {
		case errors.Is(err, acpFolderChanged):
			reason = reasonChanged
		case session != nil && session.harness == antigravityHarness && errors.Is(err, acpSignedOut):
			reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT
		}
	}
	if reason != 0 && l.endReason == 0 && !l.interrupted {
		r.signalEndLocked(l, reason, true)
		if !l.preparing {
			r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
		}
	}
	if err == nil {
		r.watchTurnLocked(l, t, reply)
	} else if !t.withheld {
		r.finishTurnLocked(t, err)
	}
	job := l.release
	if t.writing {
		l.promptWrites.Done()
	}
	r.mu.Unlock()

	if t.delivered != nil && (err == nil || !t.beganOnly) {
		return r.announceMessage(ctx, l, t, err, partial, job)
	}
	if t.delivered != nil {
		// A prompt to an idle agent that did not reach the agent reports nothing (beganOnly).
		r.mu.Lock()
		r.settleMessageLocked(l, t)
		r.mu.Unlock()
	}
	switch {
	case err == nil:
		return actionDone, nil
	case partial:
		return actionDone, waitRelease(ctx, job)
	case reason != 0 && job != nil:
		return actionFailed, waitRelease(ctx, job)
	case errors.Is(err, errPromptExpired):
		return actionExpired, nil
	default:
		return actionFailed, nil
	}
}

func (r *Runner) finishUnwritten(l *lead, t *runnerTurn, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l.turn == t && !t.withheld {
		r.finishTurnLocked(t, err)
	}
}

func (r *Runner) writePrompt(ctx context.Context, l *lead, t *runnerTurn, session *acpSession, text string, canStart func() bool) (<-chan linkv1.TurnOutcome, error) {
	chat := r.beginProjectChatTurn(ctx, l)
	if err := r.checkpoint(ctx, "before-prompt-write", l, t.number); err != nil {
		return nil, err
	}
	opts := OutputOptions{
		AgentID: l.agent, StartID: l.id, RunID: l.run, Turn: t.number, Filter: r.opts.Filter,
		promotion: l.promotion,
		Refresh:   r.opts.Refresh, Checkpoint: r.opts.Checkpoint,
		spaceAvailable: r.opts.SpaceAvailable, haltRead: l.haltRead, abort: l.startAbort, lifetime: r.ctx,
		TryEmit: func(ctx context.Context, event *linkv1.Event) (bool, error) {
			if err := turnReportReady(ctx, l, t); err != nil {
				return false, err
			}
			number, err := r.opts.Emit(ctx, event)
			return number > 0, err
		},
		StopGroup: func(context.Context) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if l.endReason == 0 && !l.interrupted {
				r.signalEndLocked(l, reasonOther, true)
				if !l.preparing {
					r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
				}
			}
			return nil
		},
	}
	session.requests.beginTurn(requestTurn{agent: l.agent, start: l.id, run: l.run, number: t.number,
		emit: func(ctx context.Context, event *linkv1.Event) error {
			return r.emitRequestReport(ctx, l, t, event)
		},
	})
	return session.promptWithHooks(ctx, text, opts, acpPromptHooks{
		files: t.files,
		beforeWrite: func() error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if l.endReason != 0 || l.interrupted || l.turn != t || t.withheld || t.finished {
				return errPromptWithheld
			}
			if !allowed(canStart) {
				return errPromptExpired
			}
			t.chat, t.writing = chat, true
			if !t.initial {
				l.promptWrites.Add(1)
			}
			return nil
		},
		failedWrite: func(n int) {
			r.mu.Lock()
			defer r.mu.Unlock()
			t.partial = n > 0
			if t.initial {
				close(l.startAbort)
			} else if t.partial {
				r.signalEndLocked(l, reasonOther, true)
				r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
			}
		},
		observed: func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			close(t.observed)
		},
		proof: func(err error) { t.proof <- err },
	})
}

// turnReportReady waits until a report of the turn may be numbered: after the start's
// AgentStarted, and after the report that a steered message began the turn.
func turnReportReady(ctx context.Context, l *lead, t *runnerTurn) error {
	select {
	case <-l.startNumber:
	case <-l.startAbort:
		return errRunnerReport
	case <-ctx.Done():
		return ctx.Err()
	}
	if t.delivered != nil {
		select {
		case <-t.delivered:
		case <-l.startAbort:
			return errRunnerReport
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// emitRequestReport numbers a report of the turn's requests, RequestAsked or RequestClosed, after
// the turn's output that the session read before the request. The session's reader waits for it,
// so the wait ends when the agent's output stops or the start ends.
func (r *Runner) emitRequestReport(ctx context.Context, l *lead, t *runnerTurn, event *linkv1.Event) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	go func() {
		select {
		case <-l.haltRead:
		case <-l.startAbort:
		case <-ctx.Done():
		}
		cancel()
	}()
	if err := turnReportReady(ctx, l, t); err != nil {
		return err
	}
	_, err := r.emit(ctx, event)
	return err
}

func (r *Runner) watchTurnLocked(l *lead, t *runnerTurn, reply <-chan linkv1.TurnOutcome) {
	session := l.session
	l.turnReports.Go(func() {
		outcome, ok := <-reply
		var message string
		// A request that still waits when the turn ends is answered with the outcome cancelled.
		// The server closes it when it applies the end of the turn.
		if session != nil {
			session.mu.Lock()
			message = session.turnDiagnostics[reply]
			delete(session.turnDiagnostics, reply)
			session.mu.Unlock()
			_ = session.cancelRequests(r.ctx, t.number)
		}
		if ok {
			r.waitSteers(t)
		}
		if ok && t.delivered != nil {
			select {
			case <-t.delivered:
			case <-r.ctx.Done():
			}
		}
		select {
		case <-l.startNumber:
		case <-l.startAbort:
			ok = false
		case <-r.ctx.Done():
			ok = false
		}
		if !ok {
			r.mu.Lock()
			r.finishTurnLocked(t, errRunnerReport)
			if failure := l.session.turnFailure(); l.endReason == 0 && failure != nil {
				r.signalEndLocked(l, turnEndReason(failure), true)
				r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
			}
			r.mu.Unlock()
			return
		}
		// The turn's end carries the tokens of its models, when the adapter reported them.
		r.mu.Lock()
		t.usage = session.takeTurnUsage(reply)
		r.mu.Unlock()
		_ = r.publishTerminal(l, t, outcome, message)
	})
}

// turnEndReason names why a later turn ends its agent. A turn whose start report names another
// folder ends it with folder changed. An unexpected server, plugin, or skill is a refused report.
func turnEndReason(failure error) linkv1.AgentReportReason {
	switch {
	case errors.Is(failure, acpFolderChanged):
		return reasonChanged
	case errors.Is(failure, acpStartReportRefused):
		return acpStartReportRefused.Reason()
	default:
		return reasonOther
	}
}

func (r *Runner) finishTurnLocked(t *runnerTurn, err error) {
	if !t.finished {
		t.err, t.finished = err, true
		close(t.numbered)
	}
}

func (r *Runner) publishTerminal(l *lead, t *runnerTurn, outcome linkv1.TurnOutcome, message string) error {
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TurnEnded{
		TurnEnded: &linkv1.TurnEnded{AgentId: l.agent, StartId: l.id, RunId: l.run, Turn: t.number, Outcome: outcome, ErrorMessage: message},
	}}
	t.chat.report(r.ctx, r.opts.Filter, event.GetTurnEnded())
	r.mu.Lock()
	event.GetTurnEnded().Usage = t.usage
	event.GetTurnEnded().ObservedSelection = l.session.modelObservation()
	t.report = event
	session := l.session
	r.mu.Unlock()

	// The newest reading of the context comes before the turn's end (context_use.go).
	if session != nil && session.setup.Context != nil {
		session.setup.Context.flush(r.ctx)
	}
	_, err := r.emit(r.ctx, event)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finishTurnLocked(t, err)
	if err != nil && l.endReason == 0 {
		r.signalEndLocked(l, reasonOther, true)
		if !l.preparing {
			r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
		}
	}
	return err
}

// Cancel addresses only the named start and turn.
func (r *Runner) Cancel(ctx context.Context, request *linkv1.CancelTurn, canStart func() bool) (linkv1.CommandOutcome, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetTurn() == 0 {
		return actionFailed, errRunnerCommand
	}
	return r.admitCancel(request, canStart)(ctx)
}

// admitCancel arms the clock of an exact cancellation when it is admitted. Acquiring the writer
// and delivering the cancel frame get ten seconds from admission, also when the cancellation waits
// for the lifecycle lock before it runs.
func (r *Runner) admitCancel(request *linkv1.CancelTurn, canStart func() bool) action {
	deadline, stop := r.opts.NewCancelTimer(cancelGrace)
	run := r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		return r.cancelTurn(ctx, request, canStart, deadline)
	})
	return func(ctx context.Context) (linkv1.CommandOutcome, error) {
		defer stop()
		return run(ctx)
	}
}

func (r *Runner) cancelTurn(ctx context.Context, request *linkv1.CancelTurn, canStart func() bool, deadline <-chan time.Time) (linkv1.CommandOutcome, error) {
	r.mu.Lock()
	if !allowed(canStart) {
		r.mu.Unlock()
		return actionExpired, nil
	}
	if ctx.Err() != nil {
		r.mu.Unlock()
		return actionFailed, ctx.Err()
	}
	l := r.leads[request.StartId]
	if l == nil || l.agent != request.AgentId {
		r.mu.Unlock()
		return actionFailed, nil
	}
	t := l.turn
	if request.Turn <= l.latest && t != nil && request.Turn != t.number {
		r.mu.Unlock()
		return actionDone, nil
	}
	if request.Turn > l.latest {
		// The server can make a waiting message its own turn before the runner began that turn.
		// The message is then withheld, and the cancellation is done once it has its place.
		if placed := r.cancelWaitingMessageLocked(l, request.Turn); placed != nil {
			r.mu.Unlock()
			select {
			case <-placed:
				return actionDone, nil
			case <-ctx.Done():
				return actionFailed, ctx.Err()
			}
		}
	}

	switch {
	case l.interrupted:
		r.mu.Unlock()
		return actionDone, r.waitInterrupted(ctx, l)
	case l.endReason != 0:
		r.mu.Unlock()
		return actionDone, r.waitLeadRelease(ctx, l)
	case t == nil || request.Turn != t.number || t.finished && t.report == nil:
		r.signalEndLocked(l, reasonOther, true)
		if !l.preparing {
			r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
		}
		r.mu.Unlock()
		return actionDone, r.waitLeadRelease(ctx, l)
	case t.report != nil:
		r.mu.Unlock()
		if err := waitTerminal(ctx, t); err != nil {
			return actionFailed, err
		}
		_, err := r.emit(ctx, t.report)
		return actionDone, err
	case t.withheld || turnObserved(t):
		r.mu.Unlock()
		return actionDone, waitTerminal(ctx, t)
	case !t.writing && l.preparing:
		l.interrupted = true
		r.haltReadLocked(l)
		if l.spawnCancel != nil {
			l.spawnCancel()
		}
		if l.process != nil {
			_ = l.process.Stop()
		}
		r.mu.Unlock()
		return actionDone, r.waitInterrupted(ctx, l)
	case !t.writing:
		t.withheld = true
		l.turnReports.Add(1)
		r.mu.Unlock()
		defer l.turnReports.Done()
		select {
		case <-t.previous:
		case <-r.ctx.Done():
			return actionFailed, r.ctx.Err()
		}
		if t.delivered != nil && !t.beganOnly {
			// The withheld message is reported before the end of its turn.
			select {
			case <-t.delivered:
			case <-r.ctx.Done():
				return actionFailed, r.ctx.Err()
			}
		}
		return actionDone, r.publishTerminal(l, t, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED, "")
	case t.cancel != nil:
		delivery := t.cancel
		r.mu.Unlock()
		select {
		case <-delivery.done:
			return actionDone, delivery.err
		case <-ctx.Done():
			return actionFailed, ctx.Err()
		}
	default:
		delivery := &cancelDelivery{done: make(chan struct{})}
		t.cancel = delivery
		r.mu.Unlock()
		delivery.err = r.deliverCancel(ctx, l, t, deadline)
		close(delivery.done)
		return actionDone, delivery.err
	}
}

func (r *Runner) waitInterrupted(ctx context.Context, l *lead) error {
	if l.startDone != nil {
		select {
		case <-l.startDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !l.record.GroupGone {
		return errGuardUnproved
	}
	return nil
}

func waitTerminal(ctx context.Context, t *runnerTurn) error {
	select {
	case <-t.numbered:
		return t.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func turnObserved(t *runnerTurn) bool {
	select {
	case <-t.observed:
		return true
	default:
		return false
	}
}

// deliverCancel writes the cancel frame before tick, the deadline that admitCancel armed. A
// deadline that passed before the delivery began writes no frame and ends the agent.
func (r *Runner) deliverCancel(ctx context.Context, l *lead, t *runnerTurn, tick <-chan time.Time) error {
	select {
	case <-tick:
		r.endUnansweredTurn(l, t, reasonOther)
		return r.waitCancelEvidence(ctx, l, t)
	default:
	}
	writeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type deliveryResult struct {
		written bool
		err     error
	}
	written := make(chan deliveryResult, 1)
	go func() {
		ok, err := l.session.cancelPrompt(writeCtx, func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return l.turn == t && l.endReason == 0 && !turnObserved(t)
		})
		written <- deliveryResult{ok, err}
	}()

	var result deliveryResult
	select {
	case result = <-written:
	case <-tick:
		r.endUnansweredTurn(l, t, reasonOther)
		cancel()
		<-written
		return r.waitCancelEvidence(ctx, l, t)
	case <-ctx.Done():
		cancel()
		<-written
		return ctx.Err()
	}
	if result.err != nil {
		r.endUnansweredTurn(l, t, reasonOther)
		return r.waitCancelEvidence(ctx, l, t)
	}
	if !result.written {
		return r.waitCancelEvidence(ctx, l, t)
	}
	// ACP asks the runner to answer every request of a cancelled turn with the outcome cancelled.
	if err := l.session.cancelRequests(ctx, t.number); err != nil {
		r.endUnansweredTurn(l, t, reasonOther)
		return r.waitCancelEvidence(ctx, l, t)
	}
	r.mu.Lock()
	if l.turn == t && l.endReason == 0 && !turnObserved(t) {
		grace, stopGrace := r.opts.NewCancelTimer(cancelGrace)
		r.workers.Go(func() {
			defer stopGrace()
			select {
			case <-grace:
				r.endUnansweredTurn(l, t, linkv1.AgentReportReason_AGENT_REPORT_REASON_CANCEL_IGNORED)
			case <-t.observed:
			case <-l.haltRead:
			case <-r.ctx.Done():
			}
		})
	}
	r.mu.Unlock()
	return nil
}

func (r *Runner) endUnansweredTurn(l *lead, t *runnerTurn, reason linkv1.AgentReportReason) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l.turn == t && l.endReason == 0 && !turnObserved(t) {
		r.signalEndLocked(l, reason, true)
		if !l.preparing {
			r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
		}
	}
}

func (r *Runner) waitCancelEvidence(ctx context.Context, l *lead, t *runnerTurn) error {
	r.mu.Lock()
	ending, successor := l.endReason != 0, l.turn != t
	r.mu.Unlock()
	if ending {
		return r.waitLeadRelease(ctx, l)
	}
	if successor {
		return nil
	}
	return waitTerminal(ctx, t)
}

// Stop confirms the exit and durable refusal of an exact start.
func (r *Runner) Stop(ctx context.Context, request *linkv1.StopAgent, canStart func() bool) (linkv1.CommandOutcome, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) {
		return actionFailed, errRunnerCommand
	}
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		return r.stopAgent(ctx, request, canStart)
	})(ctx)
}

func (r *Runner) stopAgent(ctx context.Context, request *linkv1.StopAgent, canStart func() bool) (linkv1.CommandOutcome, error) {
	if ctx.Err() != nil {
		return actionFailed, ctx.Err()
	}

	r.mu.Lock()
	if !allowed(canStart) {
		r.mu.Unlock()
		return actionExpired, nil
	}
	l := r.leads[request.StartId]
	if l == nil {
		record, err := readGuardJournal(r.journalPath(request.StartId))
		switch {
		case errors.Is(err, os.ErrNotExist):
			l = newLead(request.AgentId, request.StartId, r.opts.RunID)
		case err == nil && record.AgentID == request.AgentId && record.StartID == request.StartId:
			l = newLead(record.AgentID, record.StartID, record.RunID)
			l.record = record
			l.worktree, l.giveBack = record.Worktree, record.Phase == guardRefused && !request.GetKeepCheckout()
		default:
			r.mu.Unlock()
			return actionFailed, errGuardJournal
		}
		r.leads[l.id] = l
	}
	if l.agent != request.AgentId {
		r.mu.Unlock()
		return actionFailed, nil
	}
	// The keeper sees tool frames before the server does. Keep its decision
	// and the stop together so another frame cannot open a call in between.
	var guard *acpRequests
	if request.HarnessUpdate && l.session != nil && l.endReason == 0 {
		guard = &l.session.requests
		guard.mu.Lock()
		inCall := l.turn != nil && !l.turn.finished && len(guard.running) > 0
		if l.preparing || l.interrupted || len(guard.held) > 0 || guard.answering > 0 || inCall {
			guard.mu.Unlock()
			r.mu.Unlock()
			return actionFailed, nil
		}
	}
	if request.GetKeepCheckout() {
		if err := r.saveKeepCheckout(l.id); err != nil {
			if guard != nil {
				guard.mu.Unlock()
			}
			r.mu.Unlock()
			return actionFailed, err
		}
		l.keepCheckout = true
	}
	var latch chan struct{}
	switch {
	case l.interrupted && l.startDone != nil && l.release == nil:
		// The initial action has exclusive ownership of its refusal until it returns.
		r.mu.Unlock()
		if err := r.waitInterrupted(ctx, l); err != nil {
			return actionFailed, err
		}
		r.mu.Lock()
		if r.leads[l.id] != l {
			r.mu.Unlock()
			return r.stopAgent(ctx, request, nil)
		}
		l.interrupted = false
	case l.preparing && l.endReason == 0 && !l.spawnAttempted:
		record := l.record
		record.Phase, record.GroupGone = guardCleanupPending, true
		record.ReleaseReason, _ = json.Marshal(releaseEvidence{Reason: reasonStopped, Unheld: !l.held})
		if r.saveJournal(record) != nil {
			r.mu.Unlock()
			return actionFailed, errGuardJournal
		}
		l.record = record
		latch = make(chan struct{})
		l.stopLatch = latch
	}
	r.signalEndLocked(l, reasonStopped, true)
	if guard != nil {
		guard.mu.Unlock()
	}
	if !l.preparing {
		if l.release != nil {
			select {
			case <-l.release.done:
				l.release = nil
			default:
			}
		}
		if l.release == nil {
			r.startReleaseLocked(l, releaseEvidence{Reason: reasonStopped})
		}
	}
	r.mu.Unlock()
	if latch != nil {
		err := r.checkpoint(ctx, "stop-latched", l, 0)
		close(latch)
		if err != nil {
			return actionFailed, err
		}
	}
	job, err := r.leadRelease(ctx, l)
	if err != nil {
		return actionFailed, err
	}
	if err := waitRelease(ctx, job); err != nil {
		return actionFailed, err
	}
	if job.event.GetAgentStartFailed() != nil {
		return r.stopAgent(ctx, request, nil)
	}
	return actionDone, nil
}

func (r *Runner) waitLeadRelease(ctx context.Context, l *lead) error {
	job, err := r.leadRelease(ctx, l)
	if err != nil {
		return err
	}
	return waitRelease(ctx, job)
}

func (r *Runner) leadRelease(ctx context.Context, l *lead) (*releaseJob, error) {
	r.mu.Lock()
	job, start := l.release, l.startDone
	r.mu.Unlock()
	if job == nil && start != nil {
		select {
		case <-start:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		r.mu.Lock()
		job = l.release
		r.mu.Unlock()
	}
	if job == nil {
		return nil, errGuardUnproved
	}
	return job, nil
}
