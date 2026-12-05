package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/creack/pty"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The waits of a native session.
const (
	// nativeSubmitPause is the pause between a prompt's text and the carriage return that submits
	// it. The preflight typed the text, waited half a second, and then pressed the return.
	nativeSubmitPause = 500 * time.Millisecond
	// nativeHookPoll is how often the keeper reads the program's screen, and how often a waiting
	// message checks that its turn still runs.
	nativeHookPoll = 100 * time.Millisecond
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
	// tail belongs to the reader of output.
	tail []byte
	// transcriptMu puts the program's hooks, the reading of its transcript and of its screen, and
	// the end of a turn in one order. It guards transcript and hooksEnded.
	transcriptMu sync.Mutex
	transcript   *nativeTranscript
	// hooksEnded says that the last reading after the program's end was made, so no later hook
	// reports anything. hooksDone is closed then.
	hooksEnded bool
	hooksDone  chan struct{}

	// Runner.mu guards the fields below.
	reported    linkv1.AgentTerminalState
	screenState nativeScreenState
	working     bool
	closing     bool
	// stopping says that a stop closes the session, so its end is the stop's and not the program's.
	stopping bool
	// turn is the turn that runs in the program, or the prompt of the keeper that waits to be typed.
	// queued is a prompt of the keeper that waits behind a turn that the owner typed (rule 15): it
	// is the session's turn again when that turn ends.
	turn   *nativeTurn
	queued *nativeTurn
}

// nativeTurn is a turn that began in the program.
type nativeTurn struct {
	t             *runnerTurn
	text          string
	submitted     bool
	cancelled     bool
	typing        bool
	cancelDone    chan struct{}
	cancelSawWork bool
	// displaced says that a turn that the owner typed ran before this prompt of the keeper reached
	// the program, so the server no longer expects its turn. began says that the keeper reported
	// that the prompt begins its turn.
	displaced  bool
	began      bool
	transcript nativeTranscriptTurn
}

// owned says whether the owner typed the turn in the terminal. The server numbers such a turn, and
// the keeper names it by the identifier of its transcript reports.
func (t *nativeTurn) owned() bool {
	return t.t.number == 0
}

// endTurnLocked takes the session's turn out of the program. A prompt of the keeper that waited
// behind a turn of the owner is the session's turn again.
func (s *nativeSession) endTurnLocked() {
	s.turn, s.queued = s.queued, nil
}

// runInteractive runs a start in the interactive mode. It launches the program on the chosen or
// resumed session, waits for the program to report the session, reports AgentStarted and READY,
// and types the goal.
func (r *Runner) runInteractive(ctx, setupCtx context.Context, l *lead, request *linkv1.StartAgent) (linkv1.CommandOutcome, error) {
	s, repositoryFile, err := r.openNative(setupCtx, l, request)
	if err != nil {
		return r.finishStartupFailure(ctx, l, err)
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
		var reportErr error
		if err := s.typeInitialGoal(ctx, goal.text, goal, s.promptBegins(ctx, goal, false, &reportErr)); err != nil {
			s.endAgent(reasonOther)
			return actionFailed, nil
		}
	}
	return actionDone, nil
}

// promptBegins returns what runs between a prompt's text and the return that submits it: the
// report that the prompt begins its turn. A prompt with a dispatch order always reports it. Any
// other prompt reports it when a turn of the owner ran first, because the server then holds the
// prompt as a message that waits, and this report makes its turn the running turn again.
func (s *nativeSession) promptBegins(ctx context.Context, turn *nativeTurn, always bool, reportErr *error) func() error {
	return func() error {
		s.r.mu.Lock()
		reports := always || turn.displaced
		turn.began = reports
		s.r.mu.Unlock()
		if !reports {
			return nil
		}
		_, *reportErr = s.r.reportMessage(ctx, s.l, turn.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
		return *reportErr
	}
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
	hooks, err := r.bindNativeHooks(l, plan)
	if err != nil {
		return nil, nil, err
	}
	served := false
	defer func() {
		if !served {
			hooks.close()
		}
	}()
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
		fence: request.GetWriterFence(), master: master,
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
		Helper: r.opts.HelperExecutable, Launch: plan.launch, Directory: l.checkout.Dir, Env: plan.hook.environment(r.opts.Env),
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
		Folder: l.checkout.Path, Observe: s.observeOutput, Rules: screen.ForHarness(request.GetHarness()),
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
	hooks.attach(s)
	served = true
	r.workers.Go(s.watchScreen)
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

// observeHook applies one hook of the program in the order of its transcript. The hook that names
// the session opens the start before anything waits for the start's first report.
func (s *nativeSession) observeHook(input []byte, signal nativeSignal) {
	if signal.kind == nativeSignalReady {
		s.observe(signal)
	}
	s.transcriptMu.Lock()
	defer s.transcriptMu.Unlock()
	if s.hooksEnded {
		return
	}
	s.readTranscriptHook(input, signal)
}

// observe applies one signal of the program. Its caller holds transcriptMu, except for the signal
// that names the session. Only that signal is bound to the session's identifier: the program takes
// a new identifier when the owner clears the conversation in the terminal, and its turns stay turns
// of this start, whose hook token no other program has.
func (s *nativeSession) observe(signal nativeSignal) {
	if signal.kind == nativeSignalReady && signal.session != s.id {
		return
	}
	r := s.r
	switch signal.kind {
	case nativeSignalReady:
		s.readyOnce.Do(func() { close(s.ready) })
	case nativeSignalPrompt:
		r.mu.Lock()
		var interrupted, owner, unreported *nativeTurn
		typed := false
		if q := s.queued; q != nil && q.typing && !q.submitted && samePrompt(q.text, signal.prompt) {
			// The program took the keeper's prompt, which was typed as the owner's prompt arrived,
			// over the owner's turn, which showed no end.
			interrupted = s.turn
			s.endTurnLocked()
			q.submitted, typed = true, true
		} else if t := s.turn; t != nil {
			switch {
			case t.typing && !t.submitted && samePrompt(t.text, signal.prompt):
				t.submitted, typed = true, true
			case t.submitted:
				// The owner submitted a prompt over a turn that never showed its end: the program
				// was interrupted in its terminal, which runs no Stop hook.
				interrupted = t
				s.endTurnLocked()
			}
		}
		if t := s.turn; typed && t.displaced && !t.began {
			// The prompt was typed before the owner's turn was known, so its beginning is reported
			// now: the server holds it as a message that waits.
			t.began, unreported = true, t
		}
		if s.transcript != nil && !typed && signal.prompt != "" {
			// The owner typed this prompt (rule 15). A prompt of the keeper that the program has not
			// taken waits for the end of the owner's turn, and is typed then.
			owner = &nativeTurn{t: newRunnerTurn(0), text: signal.prompt, submitted: true,
				transcript: nativeTranscriptTurn{terminalID: newOutputItem()}}
			if waiting := s.turn; waiting != nil {
				waiting.displaced = true
				s.queued = waiting
			}
			s.turn = owner
		}
		s.screenState.hook = nativeWorking
		r.mu.Unlock()
		if interrupted != nil {
			s.drainTranscript(interrupted)
			s.finishTurn(interrupted, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
			if interrupted.cancelDone != nil {
				close(interrupted.cancelDone)
			}
		}
		if owner != nil {
			s.openTranscriptTurn(owner)
		}
		if unreported != nil {
			_, _ = r.reportMessage(r.ctx, s.l, unreported.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
		}
		s.observeScreen()
	case nativeSignalIdle, nativeSignalFailed:
		r.mu.Lock()
		ended := s.turn
		if ended != nil && ended.submitted {
			s.endTurnLocked()
		} else {
			ended = nil
		}
		s.screenState.hook = nativeIdle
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
		s.observeScreen()
		if ended != nil && ended.cancelDone != nil {
			close(ended.cancelDone)
		}
	}
}

// finishTurn reports the end of a turn after its accepted output. Its caller holds transcriptMu.
func (s *nativeSession) finishTurn(turn *nativeTurn, outcome linkv1.TurnOutcome) {
	s.finishNativeTurn(turn, outcome, "")
}

// finishNativeTurn reports the end of a turn with the keeper's own text of a failure, when it has one.
func (s *nativeSession) finishNativeTurn(turn *nativeTurn, outcome linkv1.TurnOutcome, message string) {
	// The delivery reports of the messages that the turn's hooks took go out first, so that the
	// server never sends a steered item as a prompt (native_inbox.go).
	if h := s.r.hookStateOf(s.l.id); h != nil {
		h.settleOwed()
	}
	s.flushTranscriptText(turn)
	report := s.transcriptTurnEnd(turn, outcome)
	if message != "" {
		report.ErrorMessage = message
	}
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TurnEnded{TurnEnded: report}})
	s.r.mu.Lock()
	turn.t.finished = true
	s.r.mu.Unlock()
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
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	_ = s.typePrompt(ctx, "/exit", nil, nil, nil)
	select {
	case <-s.exited:
	case <-ctx.Done():
	}
}

// idleLocked says whether the program waits for a prompt with no turn of the keeper's open.
func (s *nativeSession) idleLocked() bool {
	return !s.working && !s.closing && s.turn == nil &&
		(s.reported == nativeReady || s.reported == nativeIdle) && s.host.EmptyInput()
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
// interrupts the program, a steered message waits for a hook of the turn (native_inbox.go), an
// answer reaches the permission hook that waits for it (native_gate.go), and a stop closes the
// session before it ends the group. The other commands of an ACP session are not supported.
func (r *Runner) admitNative(cmd *linkv1.Command, l *lead, canStart func() bool) (action, error) {
	switch action := cmd.GetAction().(type) {
	case *linkv1.Command_Prompt:
		return r.admitNativePrompt(l, action.Prompt, canStart)
	case *linkv1.Command_CancelTurn:
		return r.admitNativeCancel(l, action.CancelTurn, canStart), nil
	case *linkv1.Command_Steer:
		return r.admitNativeSteer(l, action.Steer, canStart)
	case *linkv1.Command_AnswerRequest:
		return r.admitNativeAnswer(l, action.AnswerRequest, canStart)
	case *linkv1.Command_CloseWhenIdle:
		return r.admitNativeClose(l, action.CloseWhenIdle, canStart)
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
	if l.agent != request.GetAgentId() || l.preparing || l.endReason != 0 || l.interrupted || s.closing || s.turn != nil ||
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
		if s.queued == typed {
			s.queued = nil
		}
		typed.t.finished = true
		r.mu.Unlock()
	}
	if !allowed(canStart) {
		release()
		return actionExpired, nil
	}
	// A message whose hand-over through a hook ended without a receipt says that it may be a
	// repeat (native_inbox.go).
	if h := r.hookStateOf(l.id); h != nil {
		text := h.promptText(typed.t.number, typed.text)
		r.mu.Lock()
		typed.text = text
		r.mu.Unlock()
	}
	var reportErr error
	if err := s.typePrompt(ctx, typed.text, typed, canStart, s.promptBegins(ctx, typed, dispatchOrder != 0, &reportErr)); err != nil {
		release()
		r.mu.Lock()
		displaced := typed.displaced
		r.mu.Unlock()
		if errors.Is(err, errNativePromptExpired) {
			if displaced {
				// The server no longer expects this prompt's turn, so the command's outcome settles
				// nothing there. The report says that the message was not delivered.
				_, _ = r.reportMessage(ctx, l, typed.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
			}
			return actionExpired, nil
		}
		if (dispatchOrder != 0 || displaced) && reportErr == nil {
			_, _ = r.reportMessage(ctx, l, typed.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return actionFailed, err
		}
		return actionFailed, nil
	}
	return actionDone, nil
}
