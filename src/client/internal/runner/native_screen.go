package runner

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	nativeReady       = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY
	nativeWorking     = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING
	nativeIdle        = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE
	nativeWaiting     = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING
	nativeExited      = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED
	nativeCancelLimit = 3 * time.Second
	nativeGoalLimit   = 2 * time.Minute
)

var (
	errNativePromptExpired = errors.New("the prompt expired before its editor was available")
	errNativeGoalEditor    = errors.New("The program's input box did not become empty before the goal expired.")
	// errNativeReturnAbandoned says that the keeper pasted a delivery but did not write its Return,
	// because a cancellation, the end of the attempt or the end of the command's validity came
	// during the pause before it. The terminal waits for an erasure redraw or the hold deadline
	// before releasing the held keys.
	errNativeReturnAbandoned = errors.New("the delivery was abandoned before its Return")
)

type nativeEditorPrompt struct {
	turn     *nativeTurn
	revision uint64
}

type nativeScreenState struct {
	reportMu sync.Mutex
	// Runner.mu guards the hook state, the last reported dialog and editor evidence.
	hook    linkv1.AgentTerminalState
	dialog  string
	sawWork bool
	// workEscape is the revision of the owner's latest Escape when the screen last showed work.
	workEscape uint64
	typed      nativeEditorPrompt
	restore    nativeEditorPrompt
}

// watchScreen reads the program's transcript and its drawn screen until the program's group is
// gone, and the transcript once more after. The hooks reach the keeper through the hook socket
// (native_gate.go) and take the same lock (observeHook), so a hook, a record of the transcript and
// a state of the screen are applied one at a time. A dialog and the editor's return after an
// interrupt show only on the screen, and the output of a turn only in the transcript, so both are
// polled. The last reading closes hooksDone, and the report of the program's end waits for it.
func (s *nativeSession) watchScreen() {
	defer close(s.hooksDone)
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	for {
		s.transcriptMu.Lock()
		select {
		case <-s.ready:
			// Before the program named its session, no report of the start has a number to follow.
			s.pollTranscript()
		default:
		}
		s.observeScreen()
		s.transcriptMu.Unlock()
		select {
		case <-s.exited:
			s.transcriptMu.Lock()
			s.finishTranscriptOnExit()
			s.hooksEnded = true
			s.transcriptMu.Unlock()
			return
		case <-s.r.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// observeScreen combines the hook journal and the drawn state. A dialog overrides the hook state,
// and an overlay leaves the last report in place. A screen can confirm an interrupt when it
// returns from a working screen or dialog to the editor, on two readings at least screen.Settle
// apart. Its caller holds transcriptMu.
func (s *nativeSession) observeScreen() {
	var drawn screen.Observation
	var escape uint64
	settled := false
	if s.host != nil {
		drawn, settled = s.host.SettledScreen()
		_, escape = s.host.OwnerInput()
	}
	r := s.r
	r.mu.Lock()
	ended, outcome := s.trackNativeScreenLocked(drawn, settled, escape)
	state := nativeState(s.screenState.hook, drawn)
	if s.reported == nativeWaiting && drawn.State == screen.Unknown {
		state = 0
	}
	s.working = state == nativeWorking || state == nativeWaiting ||
		state == 0 && s.working
	r.mu.Unlock()
	if ended != nil {
		// What the transcript holds of the turn is reported before the turn's end.
		s.drainTranscript(ended)
		s.finishTurn(ended, outcome)
		s.flushQueue()
	}
	s.reportScreen(state, drawn.Dialog)
	if ended != nil && ended.cancelDone != nil {
		close(ended.cancelDone)
	}
	if drawn.State == screen.Idle && drawn.EditorText != "" {
		s.clearNativeRestore()
	}
}

// trackNativeScreenLocked runs after reading the hooks. Runner.mu guards the native turn. It
// returns the turn that the screen ended, with its outcome. The screen ends a turn only on a
// settled reading: an idle editor drawn for 10 to 40 milliseconds inside a turn is no return.
// While the owner has a draft during a turn, the pinned program's footer loses "esc to interrupt",
// so an occupied editor counts as a return only after an Escape of the owner or the keeper.
func (s *nativeSession) trackNativeScreenLocked(drawn screen.Observation, settled bool, escape uint64) (*nativeTurn, linkv1.TurnOutcome) {
	state := &s.screenState
	idle := drawn.State == screen.Idle && settled
	returned := idle && state.sawWork && (drawn.Input == screen.Empty || escape > state.workEscape)
	switch {
	case drawn.State == screen.Working || drawn.State == screen.Waiting:
		state.sawWork, state.workEscape = true, escape
	case returned:
		state.sawWork = false
	}
	if returned && state.hook == nativeWorking {
		state.hook = nativeIdle
	}
	turn := s.turn
	if turn == nil {
		return nil, 0
	}
	// A screen that reads idle never ends a turn that a hook opened: only the turn's Stop, or an
	// interrupt that the screen confirms, does. The pinned program draws an idle, empty editor also
	// while a queued prompt waits to run or while a late redraw follows a turn.
	keeperCancelled := turn.cancelConfirmed(drawn.State, settled)
	// The owner's Escape after the turn's prompt was submitted, by the keeper's Return or as the
	// owner's prompt hook showed, interrupts the turn also before its first output, when the program
	// fires no Stop and writes no interruption into the transcript.
	ownerCancelled := returned && turn.submitted && escape > turn.submitRevision
	if !keeperCancelled && !ownerCancelled {
		return nil, 0
	}
	if keeperCancelled && state.typed.turn == turn {
		state.restore = state.typed
	}
	// The prompts that waited behind this turn become the open turn: the pinned program runs its
	// queue right after an interrupt.
	s.endTurnLocked(false)
	state.hook = nativeIdle
	return turn, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
}

func (s *nativeSession) clearNativeRestore() {
	r := s.r
	r.mu.Lock()
	prompt := s.screenState.restore
	r.mu.Unlock()
	if prompt.turn == nil {
		return
	}
	r.mu.Lock()
	typed := prompt.turn.prompt.text
	r.mu.Unlock()
	if !s.host.ClearRestoredInput(typed, prompt.revision) {
		return
	}
	r.mu.Lock()
	if s.screenState.restore == prompt {
		s.screenState.restore = nativeEditorPrompt{}
	}
	if s.screenState.typed == prompt {
		s.screenState.typed = nativeEditorPrompt{}
	}
	r.mu.Unlock()
}

// cancelConfirmed says whether the screen confirms the interrupt of a cancelled turn: it returned
// from a working screen or a dialog to the editor, on a settled reading.
func (turn *nativeTurn) cancelConfirmed(drawn screen.State, settled bool) bool {
	if !turn.cancelled || !turn.typing {
		return false
	}
	if drawn == screen.Working || drawn == screen.Waiting {
		turn.cancelSawWork = true
	}
	return turn.cancelSawWork && drawn == screen.Idle && settled
}

func nativeState(hook linkv1.AgentTerminalState, drawn screen.Observation) linkv1.AgentTerminalState {
	switch {
	case drawn.Overlay:
		return 0
	case drawn.State == screen.Waiting:
		return nativeWaiting
	case hook != 0:
		return hook
	case drawn.State == screen.Working:
		return nativeWorking
	case drawn.State == screen.Idle:
		return nativeIdle
	default:
		return 0
	}
}

func (s *nativeSession) report(state linkv1.AgentTerminalState) {
	s.reportScreen(state, "")
}

func (s *nativeSession) reportScreen(state linkv1.AgentTerminalState, dialog string) {
	if state == 0 {
		return
	}
	r := s.r
	if dialog != "" {
		dialog = screen.NormalizeDialogText(dialog)
	}
	if dialog != "" && r.opts.Filter.Display != nil {
		dialog = screenDialog(r.opts.Filter.Display, dialog)
	}
	s.screenState.reportMu.Lock()
	defer s.screenState.reportMu.Unlock()
	r.mu.Lock()
	previous := s.reported
	skip := previous == nativeExited ||
		previous == 0 && state != nativeReady && state != nativeExited ||
		previous == state && s.screenState.dialog == dialog
	if !skip {
		s.reported, s.screenState.dialog = state, dialog
	}
	r.mu.Unlock()
	if skip {
		return
	}
	l := s.l
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentTerminal{AgentTerminal: &linkv1.AgentTerminalReport{
		AgentId: l.agent, StartId: l.id, RunId: l.run, TerminalId: s.terminal, WriterFence: s.fence, State: state, DialogText: dialog,
	}}})
}

// typePrompt waits for the editor and submits under the same input lock as the page's keys.
func (s *nativeSession) typePrompt(ctx context.Context, text string, turn *nativeTurn, canStart func() bool) error {
	return s.typeNativePrompt(ctx, ctx, text, turn, canStart)
}

// typeInitialGoal types the goal of a start. Its wait for an empty editor has a limit of its own,
// and the end of that wait ends the goal, while the start that was already reported and its
// terminal stay. A goal that still waits behind a turn of the owner then is reported as not
// delivered, as a prompt of the server is (deliverNative). A goal whose Return the keeper wrote
// waits for its receipt as long as a prompt of the server does (expireGoal).
func (s *nativeSession) typeInitialGoal(ctx context.Context, text string, goal *nativeTurn) error {
	wait, stop := context.WithTimeoutCause(ctx, nativeGoalLimit, errNativeGoalEditor)
	defer stop()
	err := s.typeNativePrompt(ctx, wait, text, goal, nil)
	if err == nil {
		go func() {
			<-goal.hold.Done()
			s.expireGoal(goal)
		}()
		return nil
	}
	if !errors.Is(err, errNativeGoalEditor) {
		return err
	}
	s.transcriptMu.Lock()
	defer s.transcriptMu.Unlock()
	r := s.r
	r.mu.Lock()
	displaced := s.queued == goal
	switch {
	case displaced:
		s.queued = nil
		goal.t.finished = true
	case s.turn == goal:
		s.turn = nil
	default:
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()
	if displaced {
		_, _ = r.reportMessage(ctx, s.l, goal.t.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		return nil
	}
	s.finishNativeTurn(goal, linkv1.TurnOutcome_TURN_OUTCOME_FAILED, errNativeGoalEditor.Error())
	return nil
}

// expireGoal ends a start whose goal no prompt hook of the program named by the receipt's deadline,
// also a resumed goal (finding M2 of the second review of x8). The start ends as errored with the
// reason of a start that did not finish before its local deadline, so that the agent does not stay
// working for ever, and the server's rules for an errored start settle the messages that the goal
// carried.
func (s *nativeSession) expireGoal(goal *nativeTurn) {
	s.transcriptMu.Lock()
	r := s.r
	r.mu.Lock()
	expired := !s.hooksEnded && !goal.submitted && !goal.t.finished && (s.turn == goal || s.queued == goal)
	if expired {
		if s.turn == goal {
			s.turn = nil
		} else {
			s.queued = nil
		}
		goal.t.finished = true
	}
	r.mu.Unlock()
	s.transcriptMu.Unlock()
	if expired {
		goal.endHold()
		s.endAgent(linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT)
	}
}

// typeNativePrompt types a delivery and writes the Return that submits it. The write of the Return is
// marked in the turn before it begins (returning), and its result after it ends (returned), so a
// prompt hook that names the text is applied after the write (awaitReturn). The owner's keys are held
// from the moment the keeper decides to type until the delivery's receipt, or until the delivery is
// given up (endHold), and at most until the receipt's deadline.
func (s *nativeSession) typeNativePrompt(ctx, editorWait context.Context, text string, turn *nativeTurn, canStart func() bool) error {
	if err := s.checkModelPolicy(); err != nil {
		return err
	}
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	allowedToType := func() bool {
		if turn == nil {
			return true
		}
		r := s.r
		r.mu.Lock()
		defer r.mu.Unlock()
		// No prompt is typed while a hook says that a turn is open.
		if s.turn != turn || turn.cancelled || s.closing || s.working || s.screenState.hook == nativeWorking || s.l.endReason != 0 {
			return false
		}
		turn.typing = true
		return true
	}
	submit := func() error {
		timer := time.NewTimer(terminal.SubmitPause)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.exited:
			return errInteractiveEnded
		case <-timer.C:
		}
		if err := s.checkModelPolicy(); err != nil {
			return err
		}
		if turn != nil {
			// The Return follows at once, under the same input lock, unless the owner's input
			// changed since the typing began (terminal.ErrOwnerTyped). The Return is decided under
			// Runner.mu, which a cancellation takes too: a cancellation, the end of the attempt, or
			// the end of the command's validity before this point abandons the delivery, and the
			// paste is erased. A cancellation after it finds the Return decided and interrupts the
			// turn that the Return opens.
			valid := allowed(canStart)
			revision, _ := s.host.OwnerInput()
			s.r.mu.Lock()
			defer s.r.mu.Unlock()
			if !valid || turn.cancelled || turn.t.finished || s.turn != turn && s.queued != turn || s.closing || s.l.endReason != 0 {
				return errNativeReturnAbandoned
			}
			s.screenState.typed = nativeEditorPrompt{turn: turn, revision: revision}
			turn.submitRevision, turn.returning = revision, make(chan struct{})
			if turn.compact {
				turn.compactAt = time.Now().Truncate(time.Millisecond)
			}
		}
		return nil
	}
	prompt := newNativePrompt(text)
	command := turn != nil && turn.compact
	if command {
		prompt = nativePrompt{text: text}
	}
	data := func(int) []byte {
		if turn != nil {
			s.r.mu.Lock()
			turn.prompt = prompt
			s.r.mu.Unlock()
		}
		if command {
			return nativeCommand(text)
		}
		return prompt.input()
	}
	// returnWritten records the end of the write of the Return. A prompt hook that waits for it
	// learns whether the keeper wrote the Return.
	returnWritten := func(err error) {
		if turn == nil {
			return
		}
		s.r.mu.Lock()
		defer s.r.mu.Unlock()
		if turn.returning == nil {
			return
		}
		turn.returned = err == nil
		if turn.compact && turn.returned {
			turn.submitted = true
		}
		close(turn.returning)
		turn.returning = nil
	}
	waitedForEditor := false
	for {
		if cause := context.Cause(editorWait); cause != nil {
			return cause
		}
		if !allowed(canStart) {
			return errNativePromptExpired
		}
		if turn != nil {
			// A prompt that waits behind a turn of the owner is still the keeper's to type.
			s.r.mu.Lock()
			removed := s.turn != turn && s.queued != turn
			s.r.mu.Unlock()
			if removed {
				return errNativePromptExpired
			}
		}
		s.clearNativeRestore()
		// The host asks allowedToType only when the editor is empty.
		asked := false
		allowedOnce := func() bool {
			asked = true
			return allowedToType()
		}
		holdLimit := time.Duration(0)
		if turn != nil {
			holdLimit = nativeReturnReceiptLimit
		}
		if attempted, hold, err := s.host.SubmitIfEmpty(data, allowedOnce, submit, holdLimit); attempted {
			if turn != nil {
				s.r.mu.Lock()
				turn.hold = hold
				s.r.mu.Unlock()
			}
			returnWritten(err)
			return err
		}
		if !asked && turn != nil && !waitedForEditor {
			// The delivery waits because the input box holds a draft (rule 12).
			waitedForEditor = true
			_ = s.r.checkpoint(ctx, "native-prompt-waits-for-editor", s.l, turn.t.number)
		}
		select {
		case <-editorWait.Done():
			return context.Cause(editorWait)
		case <-s.exited:
			return errInteractiveEnded
		case <-ticker.C:
		}
	}
}

func (r *Runner) admitNativeCancel(l *lead, request *linkv1.CancelTurn, canStart func() bool) action {
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		if !allowed(canStart) {
			return actionExpired, nil
		}
		r.mu.Lock()
		s := l.native
		turn := s.turn
		waits := s.queued != nil && s.queued.t.number == request.GetTurn()
		if waits {
			turn = s.queued
		}
		// A turn that the owner typed has no number of the keeper, so no cancellation names it.
		if turn == nil || turn.owned() || turn.t.number != request.GetTurn() || l.agent != request.GetAgentId() || turn.cancelled {
			r.mu.Unlock()
			return actionDone, nil
		}
		turn.cancelled = true
		if waits || !turn.typing || turn.returning == nil && !turn.returned {
			// A delivery whose Return is not decided yet is abandoned at its Return
			// (typeNativePrompt), so the program never runs it.
			// The program does not run this prompt, so nothing is interrupted. A prompt that waits
			// behind a turn of the owner leaves that turn running.
			if waits {
				s.queued = nil
			} else {
				s.turn = nil
			}
			r.mu.Unlock()
			s.transcriptMu.Lock()
			s.finishTurn(turn, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
			s.transcriptMu.Unlock()
			return actionDone, nil
		}
		turn.cancelDone = make(chan struct{})
		r.mu.Unlock()
		drawn := s.host.Screen()
		r.mu.Lock()
		turn.cancelSawWork = turn.cancelSawWork || drawn.State == screen.Working || drawn.State == screen.Waiting
		s.screenState.sawWork = s.screenState.sawWork || turn.cancelSawWork
		open := s.turn == turn
		r.mu.Unlock()
		if open {
			if err := s.host.Write([]byte("\x1b")); err != nil {
				return s.failNativeCancel(turn)
			}
		}
		return s.awaitNativeCancel(ctx, turn, nativeCancelLimit)
	})
}

func (s *nativeSession) awaitNativeCancel(ctx context.Context, turn *nativeTurn, limit time.Duration) (linkv1.CommandOutcome, error) {
	deadline, stop := s.r.opts.NewCancelTimer(limit)
	defer stop()
	select {
	case <-turn.cancelDone:
		r := s.r
		r.mu.Lock()
		if s.screenState.typed.turn == turn {
			s.screenState.restore = s.screenState.typed
		}
		r.mu.Unlock()
		s.clearNativeRestore()
		return actionDone, nil
	case <-s.exited:
		return actionFailed, nil
	case <-ctx.Done():
		return actionFailed, ctx.Err()
	case <-deadline:
		return s.failNativeCancel(turn)
	}
}

func (s *nativeSession) failNativeCancel(turn *nativeTurn) (linkv1.CommandOutcome, error) {
	s.transcriptMu.Lock()
	defer s.transcriptMu.Unlock()
	s.r.mu.Lock()
	if s.turn != turn {
		s.r.mu.Unlock()
		return actionDone, nil
	}
	s.endTurnLocked(true)
	s.r.mu.Unlock()
	// What the transcript holds of the turn is reported before the turn's end.
	s.drainTranscript(turn)
	s.finishNativeTurn(turn, linkv1.TurnOutcome_TURN_OUTCOME_FAILED, "The program did not confirm the interruption.")
	s.flushQueue()
	return actionFailed, nil
}

func guardProcessAttrs(handoff guardHandoff) *unix.SysProcAttr {
	if handoff.Leader && handoff.Terminal && handoff.Launch.Native != nil {
		// A size change signals the terminal's foreground group, which is the guarded
		// group. No signal is sent to a saved process identifier.
		return &unix.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	}
	return &unix.SysProcAttr{Setpgid: true}
}

// screenDialog screens the whole text of a dialog before it cuts it to the report's size, so that a
// secret across the cut is found. The text is normalized by the server's rules first
// (screen.NormalizeDialogText). The program wraps a long line over several rows, and may mark the
// wrap with a continuation sign inside its box, so a secret can also be broken by a row's end. The
// rows are rebuilt as logical lines: joined without their spaces and the box's borders, once as
// they are and once without one sign at a row's end, at a row's start, or both. A dialog whose
// rebuilt lines still hold a secret after the screening cannot be shown safely, and its text is
// withheld (issue 1931, review rounds 1 and 2).
func screenDialog(display func(string, int) string, dialog string) string {
	dialog = screen.NormalizeDialogText(dialog)
	whole := display(dialog, math.MaxInt)
	if whole == "" {
		return keeperRedacted
	}
	for _, drop := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		joined := joinDialogRows(whole, drop[0], drop[1])
		if display(joined, math.MaxInt) != joined {
			return keeperRedacted
		}
	}
	if dialog = display(dialog, screen.DialogLimit); dialog == "" {
		return keeperRedacted
	}
	return dialog
}

// joinDialogRows joins a dialog's rows without the spaces and box borders at their edges. With
// dropEnd, one sign that is neither a letter nor a digit is removed from the end of each row, and
// with dropStart from the start of each row after the first, as a continuation sign would be.
func joinDialogRows(text string, dropEnd, dropStart bool) string {
	edge := func(r rune) bool { return unicode.IsSpace(r) || r >= 0x2500 && r <= 0x257f }
	sign := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	var joined strings.Builder
	for i, row := range strings.Split(text, "\n") {
		row = strings.TrimFunc(row, edge)
		if last, size := utf8.DecodeLastRuneInString(row); dropEnd && size > 0 && sign(last) {
			row = strings.TrimFunc(row[:len(row)-size], edge)
		}
		if first, size := utf8.DecodeRuneInString(row); dropStart && i > 0 && size > 0 && sign(first) {
			row = strings.TrimFunc(row[size:], edge)
		}
		joined.WriteString(row)
	}
	return joined.String()
}
