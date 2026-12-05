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
	// pending are the prompts that the program took while a turn ran: it fired UserPromptSubmit at
	// once and queued the text. A tool result of the running turn delivers a prompt inside it when
	// the transcript's record of the delivery names it (absorbQueued, which moves it to delivered).
	// Otherwise the program takes every queued prompt into one turn after the turn's end, with no
	// UserPromptSubmit: the first opens as the turn, and the others end with it (endTurnLocked).
	// They run before a prompt of the keeper that waits in queued.
	pending   []*nativeTurn
	delivered []*nativeTurn
	// settled, withheld and opened are what the end of a turn changed in the program's queue,
	// which flushQueue reports: prompts of the keeper that ended with the turn, prompts of the keeper
	// that the program has not shown to have used, which stay with the server, and the queued turn
	// that runs now.
	settled  []*nativeTurn
	withheld []*nativeTurn
	opened   *nativeTurn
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
	displaced bool
	began     bool
	// stopped says that the program's Stop of the turn arrived. The turn takes no message after it,
	// also while its end waits for the transcript.
	stopped    bool
	transcript nativeTranscriptTurn
	// fromQueue says that the program queued this prompt while another turn ran.
	fromQueue bool
	// prompt is what the keeper typed, with the marker of the delivery. returning is closed when the
	// keeper's write of the Return that submits it has ended, and returned says that the write
	// succeeded, with no key of the owner between the start of the typing and that Return. A prompt
	// hook that names the marker waits for returning, so the write and the hooks are in one order,
	// and only a delivery whose Return the keeper wrote has a receipt (receipt).
	prompt    nativePrompt
	returning chan struct{}
	returned  bool
	// used says that the program used the delivery in a turn: its prompt hook at idle, or the
	// transcript's record of a prompt that it had queued, named the marker. Only then does the keeper
	// report that the delivery began its turn. dispatched says that the server sent the prompt with
	// a dispatch order, so the server waits for that report.
	used       bool
	dispatched bool
	// promptID is the program's identifier of the turn's prompt, from the prompt hook of a turn
	// that no other turn ran before.
	promptID string
	// submitted is the revision of the editor's input when the prompt was submitted: the keeper's
	// Return, or the owner's prompt hook. A later Escape of the owner interrupts the turn.
	submitRevision uint64
}

// receipt says whether a prompt that a hook or the transcript named is the delivery of this turn
// of the keeper: it holds the delivery's marker line, and the keeper wrote the delivery's Return.
// Nobody else can name a marker that waits, so the text of the owner is never taken for it.
func (t *nativeTurn) receipt(reported string) bool {
	return !t.owned() && t.returned && nativeMarkerIn(reported, t.prompt.marker)
}

// namesPromptRecord says whether the transcript's record of a prompt, with the program's
// identifier of the prompt, is this turn's prompt. A turn of the keeper is named by its marker. A
// turn of the owner is named by the identifier when both are known, and else by its text.
func (t *nativeTurn) namesPromptRecord(reported, id string) bool {
	if t.owned() && t.promptID != "" && id != "" {
		return t.promptID == id
	}
	return t.namesPrompt(reported)
}

// namesPrompt says whether a prompt that the transcript named is this turn's prompt.
func (t *nativeTurn) namesPrompt(reported string) bool {
	if t.owned() {
		return reported == t.text
	}
	return t.receipt(reported)
}

// owned says whether the owner typed the turn in the terminal. The server numbers such a turn, and
// the keeper names it by the identifier of its transcript reports.
func (t *nativeTurn) owned() bool {
	return t.t.number == 0
}

// endTurnLocked takes the session's turn out of the program. The prompts that the program queued
// during the turn, and that no tool result delivered inside it, run next as one turn: the pinned
// program takes all of them at the turn's end, also after an interrupt, and names each in a record
// of its own. The first opens as the session's turn and the others end with it. Otherwise a prompt
// of the keeper that waited behind a turn of the owner is the session's turn again. gone says that
// the program will run nothing more, because it ended or did not confirm an interrupt.
//
// A delivery of the keeper that ends with the turn is settled when the program used it (used);
// every other delivery of the keeper stays with the server, which delivers it again
// (flushQueue). flushQueue reports what changed.
func (s *nativeSession) endTurnLocked(gone bool) {
	ending := s.delivered
	s.delivered = nil
	if gone {
		ending = append(ending, s.pending...)
		s.pending = nil
	}
	for _, t := range ending {
		switch {
		case t.owned():
		case t.used:
			s.settled = append(s.settled, t)
		default:
			s.withheld = append(s.withheld, t)
		}
	}
	if q := s.queued; q != nil && q.returned && !q.submitted {
		// The keeper typed this prompt, and no prompt hook named its marker, so the delivery has
		// no receipt. It stays with the server, which delivers it again.
		s.withheld = append(s.withheld, q)
		s.queued = nil
	}
	if len(s.pending) > 0 {
		next := s.pending[0]
		s.delivered, s.pending = s.pending[1:], nil
		s.turn, s.opened = next, next
		return
	}
	s.turn, s.queued = s.queued, nil
}

// turnRunning says whether a turn runs in the program, so a prompt hook now is a prompt that the
// program queues.
func (s *nativeSession) turnRunning() bool {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	return s.turn != nil && s.turn.submitted
}

// turnStartedFromQueue ends the turn whose Stop is still held for its transcript when a hook of
// the next turn arrives: the program started a prompt from its queue right after that Stop. The
// earlier turn's transcript is read and its end reported before the next turn opens.
func (s *nativeSession) turnStartedFromQueue() {
	s.transcriptMu.Lock()
	defer s.transcriptMu.Unlock()
	if s.hooksEnded || s.transcript == nil || s.transcript.end == nil {
		return
	}
	s.flushTranscriptEnd(true)
}

// absorbQueued applies the transcript's record of a queued prompt that the program delivered inside
// the running turn, beside a tool result: the queued prompt that the record names ends with that
// turn. A delivery of the keeper is named by its marker and is used now; a prompt of the owner is
// named by its text. It returns a delivery of the keeper whose beginning is reported now. Its caller
// holds transcriptMu.
func (s *nativeSession) absorbQueued(prompt string) *nativeTurn {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	if t := s.turn; t == nil || !t.submitted {
		return nil
	}
	for i, t := range s.pending {
		if !t.namesPrompt(prompt) {
			continue
		}
		s.pending = append(s.pending[:i:i], s.pending[i+1:]...)
		s.delivered = append(s.delivered, t)
		return t.useLocked()
	}
	return nil
}

// useLocked marks a delivery of the keeper as used, and returns it when its beginning is reported
// now: the server sent it with a dispatch order, or holds it as a message that waits because a turn
// of the owner ran first. Runner.mu is held.
func (t *nativeTurn) useLocked() *nativeTurn {
	if t.owned() || t.used {
		return nil
	}
	t.used = true
	if (t.dispatched || t.displaced) && !t.began {
		t.began = true
		return t
	}
	return nil
}

// flushQueue reports what the end of a turn changed in the program's queue: a prompt of the keeper
// that ended with the turn, and the beginning of the queued turn that runs now. A prompt of the
// keeper that the server holds as a waiting message first reports that it began its turn. Its
// caller holds transcriptMu.
func (s *nativeSession) flushQueue() {
	r := s.r
	r.mu.Lock()
	settled, withheld, opened := s.settled, s.withheld, s.opened
	s.settled, s.withheld, s.opened = nil, nil, nil
	for _, t := range withheld {
		t.t.finished = true
	}
	var begins []*nativeTurn
	for _, t := range settled {
		if t := t.useLocked(); t != nil {
			begins = append(begins, t)
		}
	}
	if opened != nil {
		s.screenState.hook = nativeWorking
	}
	r.mu.Unlock()
	for _, t := range withheld {
		// The program may still hold the text. The server keeps the message waiting and begins
		// its next Prompt with the line of a possible repeat.
		_, _ = r.reportMessage(r.ctx, s.l, t.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
	}
	for _, t := range begins {
		_, _ = r.reportMessage(r.ctx, s.l, t.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	}
	for _, t := range settled {
		outcome := linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
		if t.cancelled {
			outcome = linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
		}
		s.finishTurn(t, outcome)
	}
	if opened != nil && opened.owned() {
		s.openTranscriptTurn(opened)
	}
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
		if err := s.typeInitialGoal(ctx, goal.text, goal); err != nil {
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
		var revision uint64
		if s.host != nil {
			revision, _ = s.host.OwnerInput()
		}
		s.awaitReturn(signal.prompt)
		r.mu.Lock()
		var owner, unreported *nativeTurn
		typed := false
		// The program queues a prompt that arrives while a turn runs, and the turn runs on. The
		// hook of a queued prompt names the running turn's identifier, so the queued delivery is
		// used only when the transcript's record of it names its marker (acceptPrompt, absorbQueued).
		running := s.turn != nil && s.turn.submitted
		if q := s.queued; q != nil && !q.submitted && q.receipt(signal.prompt) {
			// The keeper's prompt, typed as the owner's prompt arrived, reached the program while
			// the owner's turn runs, so the program queued it.
			s.queued = nil
			q.submitted, q.fromQueue, typed = true, true, true
			s.pending = append(s.pending, q)
		} else if t := s.turn; t != nil && !t.submitted && t.receipt(signal.prompt) {
			// The program took the delivery at idle, and its hook names the delivery's own
			// identifier: the delivery begins its turn now.
			t.submitted, typed, t.promptID = true, true, signal.promptID
			unreported = t.useLocked()
		}
		if s.transcript != nil && !typed && signal.prompt != "" {
			// The owner typed this prompt (rule 15), or the keeper cannot tell it from the owner's.
			// The server stores it as the program named it.
			typedByOwner := &nativeTurn{t: newRunnerTurn(0), text: signal.prompt, submitted: true,
				submitRevision: revision, transcript: nativeTranscriptTurn{terminalID: newOutputItem()}}
			if running {
				typedByOwner.fromQueue = true
				s.pending = append(s.pending, typedByOwner)
			} else {
				typedByOwner.promptID = signal.promptID
				// A prompt of the keeper that the program has not taken waits for the end of the
				// owner's turn, and is typed then.
				owner = typedByOwner
				if waiting := s.turn; waiting != nil {
					waiting.displaced = true
					s.queued = waiting
				}
				s.turn = owner
			}
		}
		s.screenState.hook = nativeWorking
		r.mu.Unlock()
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
			s.endTurnLocked(false)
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
			s.flushQueue()
		}
		s.observeScreen()
		if ended != nil && ended.cancelDone != nil {
			close(ended.cancelDone)
		}
	}
}

// awaitReturn waits, before a prompt hook is applied, for the end of the keeper's write of a Return
// whose delivery the hook names, so that the hook sees whether the keeper wrote that Return. The
// write takes no lock of the hooks, and the wait is no longer than the write.
func (s *nativeSession) awaitReturn(reported string) {
	s.r.mu.Lock()
	var wait chan struct{}
	for _, t := range []*nativeTurn{s.turn, s.queued} {
		if t != nil && t.returning != nil && nativeMarkerIn(reported, t.prompt.marker) {
			wait = t.returning
		}
	}
	s.r.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-s.exited:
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

// close asks the program to close its session: it discards unsent text in the input box with one
// Ctrl+C and types /exit, which ends the pinned program also while a turn works. It waits until the
// program's group is gone or the wait ends.
func (s *nativeSession) close(ctx context.Context, wait time.Duration) {
	r := s.r
	r.mu.Lock()
	closing := s.closing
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
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	_ = s.typeExit(ctx, nil)
	select {
	case <-s.exited:
	case <-ctx.Done():
	}
}

// nativeDiscardGap is the least time between two Ctrl+C of the keeper. The pinned program shows
// "Press Ctrl-C again to exit" for 0.8 seconds after a Ctrl+C, and a second one inside that time
// ends it without its SessionEnd hook.
var nativeDiscardGap = 1500 * time.Millisecond

// errNativeExitStopped stops the typing of /exit when its condition no longer holds.
var errNativeExitStopped = errors.New("the condition of the close no longer holds")

// typeExit types /exit into the program's empty input box. Unsent text in the box is discarded by
// one Ctrl+C; the keeper then waits until the screen reads the editor again, idle or working, and
// presses Ctrl+C again only when text is still there and nativeDiscardGap has passed. /exit is a
// command that the keeper types on purpose, so it never goes through the path of a message
// (nativeInput). It returns when /exit was submitted, when proceed reports false, or when the
// context ends.
func (s *nativeSession) typeExit(ctx context.Context, proceed func() bool) error {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	var discarded time.Time
	allowed := func() bool { return proceed == nil || proceed() }
	before := func() error {
		timer := time.NewTimer(nativeSubmitPause)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.exited:
			return errInteractiveEnded
		case <-timer.C:
		}
		if !allowed() {
			return errNativeExitStopped
		}
		return nil
	}
	for {
		if !allowed() {
			return errNativeExitStopped
		}
		if attempted, err := s.host.SubmitCommandIfEmpty(nativeCommand("/exit"), allowed, before); attempted {
			return err
		}
		// The terminal knows of a draft that the screen does not show, such as a space before
		// the cursor at the start of the editor, and checks it under the input lock.
		if time.Since(discarded) >= nativeDiscardGap && s.host.DiscardDraft() {
			discarded = time.Now()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.exited:
			return errInteractiveEnded
		case <-ticker.C:
		}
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
	if len(request.GetAttachments()) != 0 || newNativePrompt(request.GetText(), "").text == "" {
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionUnsupported, nil }), nil
	}
	t := newRunnerTurn(turn)
	l.turn, l.latest = t, max(l.latest, turn)
	l.dispatchOrder = max(l.dispatchOrder, dispatchOrder)
	typed := &nativeTurn{t: t, text: request.GetText(), dispatched: dispatchOrder != 0}
	s.turn = typed
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		return r.deliverNative(ctx, l, s, typed, dispatchOrder, canStart)
	}), nil
}

// deliverNative types an admitted prompt. A prompt with a dispatch order reports that it began its
// turn on its receipt (observe, acceptPrompt).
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
	if err := s.typePrompt(ctx, typed.text, typed, canStart); err != nil {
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
		if dispatchOrder != 0 || displaced {
			_, _ = r.reportMessage(ctx, l, typed.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return actionFailed, err
		}
		return actionFailed, nil
	}
	return actionDone, nil
}
