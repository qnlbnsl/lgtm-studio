package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/creack/pty"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The waits of a native session.
const (
	// nativeSubmitPause is the pause between a prompt's text and the carriage return that submits
	// it. The preflight typed the text, waited half a second, and then pressed the return.
	nativeSubmitPause = 500 * time.Millisecond
	// nativeHookPoll is how often the keeper reads the program's hook file.
	nativeHookPoll = 100 * time.Millisecond
	// nativeCancelSettle is how long a cancelled turn may take to show its end. The program runs no
	// Stop hook after an interrupt, so the turn ends as cancelled after this wait.
	nativeCancelSettle = time.Second
	// nativeExitGrace is how long a program has to close its session after /exit before a stop
	// ends its group.
	nativeExitGrace = 3 * time.Second
	// nativeTerminalHold bounds the wait for the terminal's end after the program's end.
	nativeTerminalHold = 5 * time.Second
)

// cursorQuery is the program's question for the cursor position, and cursorAnswer the answer that
// the keeper gives. The program waits for an answer at its start.
var (
	cursorQuery  = []byte("\x1b[6n")
	cursorAnswer = []byte("\x1b[1;1R")
)

// nativeSession is the native program of one interactive start, held by the start's keeper.
type nativeSession struct {
	r        *Runner
	l        *lead
	adapter  *nativeAdapter
	id       string
	terminal string
	fence    uint64
	hooks    string
	master   *os.File
	host     *terminal.AgentHost
	process  *guardProcess

	// ready is closed when the program reports its session, exited when its group is gone, and
	// drained when its end was reported and its terminal ended.
	ready   chan struct{}
	exited  chan struct{}
	drained chan struct{}
	// served is closed once host is set.
	served    chan struct{}
	readyOnce sync.Once
	abortOnce sync.Once

	// emitMu keeps the session's reports in order.
	emitMu sync.Mutex
	// hookOffset and tail belong to the readers of hooks and output.
	hookOffset   int64
	hookRest     []byte
	hooksDone    chan struct{}
	transcriptMu sync.Mutex
	transcript   *nativeTranscript
	tail         []byte

	// Runner.mu guards the fields below.
	reported linkv1.AgentTerminalState
	working  bool
	closing  bool
	// stopping says that a stop closes the session, so its end is the stop's and not the program's.
	stopping bool
	turn     *nativeTurn
}

// nativeTurn is a turn that began in the program.
type nativeTurn struct {
	t          *runnerTurn
	text       string
	submitted  bool
	cancelled  bool
	transcript nativeTranscriptTurn
}

// runInteractive runs a start in the interactive mode. It launches the program on the chosen or
// resumed session, waits for the program to report the session, reports AgentStarted and READY,
// and types the goal.
func (r *Runner) runInteractive(ctx, setupCtx context.Context, l *lead, request *linkv1.StartAgent) (linkv1.CommandOutcome, error) {
	s, repositoryFile, err := r.openNative(setupCtx, l, request)
	if err != nil {
		return r.finishStartup(ctx, l, startupReason(err))
	}
	select {
	case <-s.ready:
	case <-s.exited:
		err = errInteractiveEnded
	case <-setupCtx.Done():
		err = setupCtx.Err()
	}
	if err != nil {
		s.abort()
		return r.finishStartup(ctx, l, startupReason(err))
	}
	started := &linkv1.AgentStarted{
		AgentId: l.agent, StartId: l.id, RunId: l.run, SessionId: s.id,
		ModelId: r.optionalKey(request.GetModelId(), 128), ModeId: r.optionalKey(harnessPermissionMode(request.GetHarness(), request.GetPermissionLevel()), 128),
		RepositoryFile: repositoryFile, SkippedReadOnlyFolders: s.process.skippedReadOnlyFolders,
	}
	if l.checkout.Branch != nil {
		started.CheckedOutBranch = r.optionalKey(*l.checkout.Branch, 1024)
	}
	if request.WorktreeBranch != nil {
		started.WorktreePath = r.optionalKey(l.checkout.Path, 8192)
	}
	err = r.checkpoint(ctx, "before-agent-started-buffered", l, 0)
	var number uint64
	if err == nil {
		number, err = r.emit(ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentStarted{AgentStarted: started}})
	}
	if number > 0 {
		close(l.startNumber)
		err = r.checkpoint(ctx, "after-agent-started-buffered", l, number)
	}
	r.mu.Lock()
	l.preparing = false
	beforeStart := number == 0 && l.endReason == 0
	if number == 0 {
		s.abort()
		r.signalEndLocked(l, reasonOther, true)
	}
	ending := l.endReason != 0
	if ending {
		r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason, BeforeStart: beforeStart})
	}
	var goal *nativeTurn
	if !ending && !resumeWithoutTurn(request) {
		goal = &nativeTurn{t: l.turn, text: request.GetGoal()}
		s.turn = goal
	}
	r.mu.Unlock()
	if err != nil {
		return actionFailed, err
	}
	if ending {
		return actionDone, nil
	}
	s.report(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)
	if goal != nil {
		if err := s.typePrompt(ctx, goal.text, nil); err != nil {
			s.endAgent(reasonOther)
			return actionFailed, nil
		}
	}
	return actionDone, nil
}

// openNative prepares and launches the program of a start, and serves its terminal.
func (r *Runner) openNative(ctx context.Context, l *lead, request *linkv1.StartAgent) (*nativeSession, *linkv1.RepositoryFile, error) {
	adapter := nativeAdapterOf(request.GetHarness())
	if adapter == nil || !adapter.proven {
		return nil, nil, errInteractiveRefused
	}
	// The instructions and the approved repository file travel on the program's command line.
	instructions, err := fetchInstructions(ctx, r.opts.Instructions, request, l.id, nil)
	if err != nil {
		return nil, nil, err
	}
	repositoryFile, given := readRepositoryFile(l.checkout.Dir, request.GetHarness(), request.GetApprovedRepositoryFiles())
	launch, err := r.resolveLaunch(ctx, l, request)
	if err != nil {
		return nil, nil, err
	}
	// A start with a tools grant gets the MCP server lgtm, whose child redeems a launch ticket, as an
	// ACP start does (openStart, issue 1905). The tool server lists the tools of the start's set.
	r.mu.Lock()
	l.toolSet = request.GetToolSet()
	r.mu.Unlock()
	if request.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED {
		if launch.Tools, err = r.grantTools(l); err != nil {
			return nil, nil, err
		}
		if box := launch.Sandbox; box != nil && len(launch.Tools.Args) == 2 {
			// The tool server connects to the runner's socket from inside the sandbox.
			shown := *box
			shown.ToolSocket = launch.Tools.Args[1]
			launch.Sandbox = &shown
		}
	}
	plan, err := planNative(launch, request, l.checkout.Path, withRepositoryFile(instructions, given))
	if err != nil {
		return nil, nil, err
	}
	if err := adapter.prepare(plan); err != nil {
		return nil, nil, err
	}
	if err := r.checkpoint(ctx, "before-guard-spawn", l, 0); err != nil {
		return nil, nil, err
	}
	master, program, err := pty.Open()
	if err != nil {
		return nil, nil, acpSetupFailed
	}
	defer program.Close()
	// The program's side holds the size. Setting it on the master would make its reads blocking.
	_ = pty.Setsize(program, &pty.Winsize{Cols: nativeColumns, Rows: nativeRows})
	s := &nativeSession{
		r: r, l: l, adapter: adapter, id: plan.session, terminal: request.GetTerminalId(),
		fence: request.GetWriterFence(), hooks: plan.hooks, master: master,
		ready: make(chan struct{}), exited: make(chan struct{}), drained: make(chan struct{}),
		served: make(chan struct{}), hooksDone: make(chan struct{}),
	}
	if adapter.transcript != nil {
		s.transcript = adapter.transcript(plan)
	}

	r.mu.Lock()
	if l.endReason != 0 || l.interrupted || r.closing {
		r.mu.Unlock()
		_ = master.Close()
		return nil, nil, errRunnerStopping
	}
	spawnCtx, cancelSpawn := context.WithCancel(ctx)
	l.spawnAttempted, l.spawnCancel = true, cancelSpawn
	r.mu.Unlock()
	process, err := r.opts.StartGuard(spawnCtx, guardSpec{
		Helper: r.opts.HelperExecutable, Launch: plan.launch, Directory: l.checkout.Dir, Env: r.opts.Env,
		JournalPath: r.journalPath(l.id), StartupLimit: r.opts.GuardStartupLimit, Terminal: program,
	})
	cancelSpawn()
	// The program holds its own copy of its side. Without the keeper's, the master reports the
	// program's end.
	_ = program.Close()
	r.mu.Lock()
	l.spawnCancel = nil
	l.process = process
	stopping := l.endReason != 0 || l.interrupted
	if stopping && process != nil {
		_ = process.Stop()
	}
	r.mu.Unlock()
	if err != nil || stopping {
		_ = master.Close()
		if err == nil {
			err = errRunnerStopping
		}
		return nil, nil, err
	}
	s.process = process
	host, err := terminal.ServeAgent(terminal.AgentOptions{
		ID: s.terminal, Agent: l.agent, Records: r.nativeTerminalRecords(), Master: master,
		Folder: l.checkout.Path, Observe: s.observeOutput,
	})
	if err != nil {
		r.mu.Lock()
		_ = process.Stop()
		r.mu.Unlock()
		_ = process.GroupGone(context.Background())
		_ = master.Close()
		return nil, nil, acpSetupFailed
	}
	s.host = host
	close(s.served)
	r.mu.Lock()
	l.native = s
	r.mu.Unlock()
	r.natives.Store(l.id, l)
	r.workers.Go(s.watchHooks)
	r.workers.Go(s.watchExit)
	if err := r.checkpoint(ctx, "after-guard-spawn", l, 0); err != nil {
		return nil, nil, err
	}
	return s, repositoryFile, nil
}

// abort says that the start's AgentStarted will not be numbered, so no report of the session
// waits for it.
func (s *nativeSession) abort() {
	s.abortOnce.Do(func() { close(s.l.startAbort) })
}

// observeOutput answers the program's question for the cursor position. The question may be split
// across two reads, so the last bytes of a read are kept.
func (s *nativeSession) observeOutput(data []byte) {
	joined := append(s.tail, data...)
	count := bytes.Count(joined, cursorQuery)
	keep := min(len(joined), len(cursorQuery)-1)
	s.tail = append(s.tail[:0], joined[len(joined)-keep:]...)
	if bytes.HasSuffix(joined, cursorQuery) {
		// The kept bytes belong to the question that was answered.
		s.tail = s.tail[:0]
	}
	for range count {
		go func() {
			select {
			case <-s.served:
				_ = s.host.Write(cursorAnswer)
			case <-s.exited:
			}
		}()
	}
}

// watchHooks reads the program's hook file until the program's group is gone, and once more after.
func (s *nativeSession) watchHooks() {
	defer close(s.hooksDone)
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	for {
		s.transcriptMu.Lock()
		s.readHooks()
		s.pollTranscript()
		s.transcriptMu.Unlock()
		select {
		case <-s.exited:
			s.transcriptMu.Lock()
			s.readHooks()
			s.finishTranscriptOnExit()
			s.transcriptMu.Unlock()
			return
		case <-s.r.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// readHooks reads the complete records that the hooks appended since the last read.
func (s *nativeSession) readHooks() {
	file, err := os.Open(s.hooks)
	if err != nil {
		return
	}
	defer file.Close()
	if _, err := file.Seek(s.hookOffset, io.SeekStart); err != nil {
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, nativeHookLimit))
	if err != nil || len(data) == 0 {
		return
	}
	s.hookOffset += int64(len(data))
	data = append(s.hookRest, data...)
	last := bytes.LastIndexByte(data, '\n')
	if last < 0 {
		s.hookRest = data
		if len(s.hookRest) > nativeHookLimit {
			s.hookRest = nil
		}
		return
	}
	s.hookRest = append([]byte(nil), data[last+1:]...)
	for _, line := range bytes.Split(data[:last], []byte("\n")) {
		if line = bytes.TrimSpace(line); len(line) == 0 {
			continue
		}
		signal, _ := s.adapter.signal(line)
		s.readTranscriptHook(line, signal)
	}
}

// observe applies one signal of the program.
func (s *nativeSession) observe(signal nativeSignal) {
	r := s.r
	switch signal.kind {
	case nativeSignalReady:
		if signal.session == s.id {
			s.readyOnce.Do(func() { close(s.ready) })
		}
	case nativeSignalPrompt:
		r.mu.Lock()
		var interrupted *nativeTurn
		if t := s.turn; t != nil {
			switch {
			case !t.submitted && samePrompt(t.text, signal.prompt):
				t.submitted = true
			case t.submitted:
				// The owner submitted a prompt over a turn that never showed its end: the program
				// was interrupted in its terminal, which runs no Stop hook.
				interrupted, s.turn = t, nil
			}
		}
		var owner *nativeTurn
		if s.transcript != nil && (s.turn == nil || !s.turn.submitted) && signal.prompt != "" {
			owner = &nativeTurn{t: newRunnerTurn(0), text: signal.prompt, submitted: true}
			s.turn = owner
		}
		s.working = true
		r.mu.Unlock()
		if interrupted != nil {
			s.drainTranscript(interrupted)
			s.finishTurn(interrupted, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		}
		if owner != nil {
			s.openTranscriptTurn(owner)
		}
		s.report(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING)
	case nativeSignalIdle, nativeSignalFailed:
		r.mu.Lock()
		ended := s.turn
		if ended != nil && ended.submitted {
			s.turn = nil
		} else {
			ended = nil
		}
		s.working = false
		r.mu.Unlock()
		if ended != nil {
			outcome := linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
			switch {
			case ended.cancelled:
				outcome = linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
			case ended.transcript.outcome != linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED:
				outcome = ended.transcript.outcome
			case signal.kind == nativeSignalFailed:
				outcome = linkv1.TurnOutcome_TURN_OUTCOME_FAILED
			}
			s.finishTurn(ended, outcome)
		}
		s.report(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE)
	}
}

// finishTurn reports the end of a turn after its accepted output.
func (s *nativeSession) finishTurn(turn *nativeTurn, outcome linkv1.TurnOutcome) {
	s.flushTranscriptText(turn)
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TurnEnded{TurnEnded: s.transcriptTurnEnd(turn, outcome)}})
	s.r.mu.Lock()
	turn.t.finished = true
	s.r.mu.Unlock()
}

// report sends the program's state when it changed.
func (s *nativeSession) report(state linkv1.AgentTerminalState) {
	r := s.r
	r.mu.Lock()
	same := s.reported == state
	s.reported = state
	r.mu.Unlock()
	if same {
		return
	}
	l := s.l
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentTerminal{AgentTerminal: &linkv1.AgentTerminalReport{
		AgentId: l.agent, StartId: l.id, RunId: l.run, TerminalId: s.terminal, WriterFence: s.fence, State: state,
	}}})
}

// emit numbers one report of the session after the start's AgentStarted. A report that the link
// refuses ends the agent, because the server would not know the session's state.
func (s *nativeSession) emit(event *linkv1.Event) {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	r, l := s.r, s.l
	select {
	case <-l.startNumber:
	case <-l.startAbort:
		return
	case <-r.ctx.Done():
		return
	}
	if _, err := r.emit(r.ctx, event); err != nil && r.ctx.Err() == nil {
		s.endAgent(reasonOther)
	}
}

// endAgent ends the agent with a reason, as a stop does.
func (s *nativeSession) endAgent(reason linkv1.AgentReportReason) {
	r, l := s.r, s.l
	r.mu.Lock()
	defer r.mu.Unlock()
	if l.endReason != 0 || l.interrupted {
		return
	}
	r.signalEndLocked(l, reason, true)
	if !l.preparing {
		r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
	}
}

// watchExit waits until the program's group is gone, reports EXITED, ends the terminal, and ends
// the agent when nothing else ended it.
func (s *nativeSession) watchExit() {
	defer close(s.drained)
	<-s.process.done
	close(s.exited)
	<-s.hooksDone
	r, l := s.r, s.l
	r.mu.Lock()
	if l.endReason == 0 && !l.interrupted && !s.stopping {
		// The program ended by itself, or closed its session for a handover.
		r.signalEndLocked(l, reasonExited, false)
		if !l.preparing {
			r.startReleaseLocked(l, releaseEvidence{Reason: reasonExited})
		}
	}
	r.mu.Unlock()
	s.report(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED)
	s.host.End(0)
	select {
	case <-s.host.Done():
	case <-time.After(nativeTerminalHold):
	}
	_ = s.master.Close()
}

// typePrompt types a prompt and submits it. before, when set, runs between the text and the
// return, so that a report that the prompt began a turn precedes the turn's own reports.
func (s *nativeSession) typePrompt(ctx context.Context, text string, before func() error) error {
	if err := s.host.Write(nativeInput(text)); err != nil {
		return err
	}
	timer := time.NewTimer(nativeSubmitPause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.exited:
		return errInteractiveEnded
	case <-timer.C:
	}
	if before != nil {
		if err := before(); err != nil {
			return err
		}
	}
	return s.host.Write([]byte("\r"))
}

// close asks the program to close its session: an interrupt of a running turn, then /exit. It
// waits until the program's group is gone or the wait ends.
func (s *nativeSession) close(ctx context.Context, wait time.Duration) {
	r := s.r
	r.mu.Lock()
	working, closing := s.working, s.closing
	s.closing = true
	r.mu.Unlock()
	if closing {
		return
	}
	select {
	case <-s.exited:
		return
	default:
	}
	if working {
		_ = s.host.Write([]byte("\x1b"))
	}
	_ = s.typePrompt(ctx, "/exit", nil)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-s.exited:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// idleLocked says whether the program waits for a prompt with no turn of the keeper's open.
func (s *nativeSession) idleLocked() bool {
	return !s.working && !s.closing && s.turn == nil &&
		(s.reported == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY || s.reported == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE)
}

// nativeLeadOf returns the interactive lead that an agent's command names, or nil. Admission
// takes no lock of the runner, as an ACP cancellation's does not.
func (r *Runner) nativeLeadOf(cmd *linkv1.Command) *lead {
	start := KeptCommandStart(cmd)
	if start == "" {
		return nil
	}
	if l, ok := r.natives.Load(start); ok {
		return l.(*lead)
	}
	return nil
}

// admitNative admits a command of an interactive start: a prompt is typed, a cancellation
// interrupts the program, and a stop closes the session before it ends the group. The other
// commands of an ACP session are not supported.
func (r *Runner) admitNative(cmd *linkv1.Command, l *lead, canStart func() bool) (action, error) {
	switch action := cmd.GetAction().(type) {
	case *linkv1.Command_Prompt:
		return r.admitNativePrompt(l, action.Prompt, canStart)
	case *linkv1.Command_CancelTurn:
		return r.admitNativeCancel(l, action.CancelTurn, canStart), nil
	case *linkv1.Command_StopAgent:
		request := action.StopAgent
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			if !allowed(canStart) {
				return actionExpired, nil
			}
			r.mu.Lock()
			s := l.native
			closes := s != nil && l.agent == request.GetAgentId()
			if closes {
				s.stopping = true
			}
			r.mu.Unlock()
			if closes {
				s.close(ctx, nativeExitGrace)
			}
			return r.stopAgent(ctx, request, canStart)
		}), nil
	default:
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionUnsupported, nil }), nil
	}
}

// admitNativePrompt admits a prompt while the program waits for one and no turn of the keeper is
// open. A prompt with attached files is not supported.
func (r *Runner) admitNativePrompt(l *lead, request *linkv1.Prompt, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetTurn() == 0 {
		return nil, errRunnerCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, errRunnerStopping
	}
	s := l.native
	turn, dispatchOrder := request.GetTurn(), request.GetDispatchOrder()
	if l.agent != request.GetAgentId() || l.preparing || l.endReason != 0 || l.interrupted || !s.idleLocked() ||
		turn == l.turn.number || dispatchOrder == 0 && turn <= l.latest || dispatchOrder != 0 && dispatchOrder <= l.dispatchOrder {
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			return refusedAction(ctx, canStart)
		}), nil
	}
	if len(request.GetAttachments()) != 0 || len(nativeInput(request.GetText())) == 0 {
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionUnsupported, nil }), nil
	}
	t := newRunnerTurn(turn)
	l.turn, l.latest = t, max(l.latest, turn)
	l.dispatchOrder = max(l.dispatchOrder, dispatchOrder)
	typed := &nativeTurn{t: t, text: request.GetText()}
	s.turn = typed
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		return r.deliverNative(ctx, l, s, typed, dispatchOrder, canStart)
	}), nil
}

// deliverNative types an admitted prompt. A prompt with a dispatch order reports that it began
// its turn before the return that submits it.
func (r *Runner) deliverNative(ctx context.Context, l *lead, s *nativeSession, typed *nativeTurn, dispatchOrder uint64, canStart func() bool) (linkv1.CommandOutcome, error) {
	release := func() {
		r.mu.Lock()
		if s.turn == typed {
			s.turn = nil
		}
		typed.t.finished = true
		r.mu.Unlock()
	}
	if !allowed(canStart) {
		release()
		return actionExpired, nil
	}
	var reportErr error
	before := func() error {
		if dispatchOrder == 0 {
			return nil
		}
		_, reportErr = r.reportMessage(ctx, l, typed.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
		return reportErr
	}
	if err := s.typePrompt(ctx, typed.text, before); err != nil {
		release()
		if dispatchOrder != 0 && reportErr == nil {
			_, _ = r.reportMessage(ctx, l, typed.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return actionFailed, err
		}
		return actionFailed, nil
	}
	return actionDone, nil
}

// admitNativeCancel interrupts the program's running turn when it is the named turn of the keeper.
// The program runs no Stop hook after an interrupt, so the turn ends as cancelled after a short
// wait unless it showed its end already. A turn that is not running is done.
func (r *Runner) admitNativeCancel(l *lead, request *linkv1.CancelTurn, canStart func() bool) action {
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		if !allowed(canStart) {
			return actionExpired, nil
		}
		r.mu.Lock()
		s := l.native
		turn := s.turn
		running := turn != nil && turn.t.number == request.GetTurn() && l.agent == request.GetAgentId() && !turn.cancelled
		if running {
			turn.cancelled = true
		}
		r.mu.Unlock()
		if !running {
			return actionDone, nil
		}
		if err := s.host.Write([]byte("\x1b")); err != nil {
			return actionFailed, nil
		}
		timer := time.NewTimer(nativeCancelSettle)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-s.exited:
			return actionDone, nil
		case <-ctx.Done():
			return actionFailed, ctx.Err()
		}
		s.transcriptMu.Lock()
		defer s.transcriptMu.Unlock()
		r.mu.Lock()
		open := s.turn == turn
		if open {
			s.turn, s.working = nil, false
		}
		r.mu.Unlock()
		if open {
			s.drainTranscript(turn)
			s.finishTurn(turn, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
			s.report(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE)
		}
		return actionDone, nil
	})
}
