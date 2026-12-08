package runner

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The sign-in attempts of stage 2, part 6, rules 62 to 68 and 74. The server starts an attempt with
// BeginSignIn for one sign-in on this machine, and the attempt ends with SignInFinished.
//
// The terminal method runs the harness's own sign-in program under the guard, in a new harness
// folder, in a pseudo-terminal. For Claude Code the program is `claude setup-token`. The client
// relays the program's output in SignInOutput, masked, and writes the owner's keys of SignInInput to
// it. When the output holds the token, the output filter learns the token before any output that
// holds it is relayed, and the client stores the token with PutSignIn.
//
// The method of an existing folder reads the sign-in that a login folder already holds, which is
// `.credentials.json` for Claude Code, and stores it with PutSignIn as this machine's session.

const (
	// signInAttemptLimit bounds one attempt, as the expiry of BeginSignIn does.
	signInAttemptLimit = 15 * time.Minute
	// signInAttemptsAtOnce bounds the attempts that run at the same time on one machine.
	signInAttemptsAtOnce = 4
	// signInOutputLimit is the most output of one attempt that the client relays (rule 74).
	signInOutputLimit = 64 << 10
	// signInPieceLimit is the most output in one SignInOutput.
	signInPieceLimit = 16384
	// signInInputLimit is the most bytes of one SignInInput.
	signInInputLimit = 4096
	// signInHeldInputs bounds the inputs that wait for the terminal or for an earlier sequence.
	signInHeldInputs = 64
	signInReadSize   = 4096
	// signInTokenGrace is how long the program may still run after the client stored its token.
	signInTokenGrace = 5 * time.Second
	// signInReaderWait is how long the client waits for the reader of the terminal after the
	// program's group ended, before it closes the terminal.
	signInReaderWait = 2 * time.Second
	// The initial size applies until the website opens its terminal and sends its dimensions.
	signInTerminalRows    = 24
	signInTerminalColumns = 80

	claudeSignInProgram   = "claude"
	claudeSetupToken      = "setup-token"
	claudeCredentialsName = ".credentials.json"
	// claudeSessionLimit is the largest session document of a login folder.
	claudeSessionLimit = 32768
	// claudeTokenPrefix starts every token that `claude setup-token` prints, and claudeTokenShortest
	// is the shortest text after which a token is believed.
	claudeTokenPrefix   = "sk-ant-oat"
	claudeTokenShortest = 40
)

// errSignInCancelled is the cause of an attempt that CancelSignIn ended.
var errSignInCancelled = errors.New("runner: the sign-in attempt was cancelled")

// SignInStore is the link's caller of PutSignIn. The process gives the runner one that registers
// with the output filter each secret that MaskSignIn names, in every form that the filter masks.
type SignInStore interface {
	// MaskSignIn makes the output filter mask the values from now on. The client calls it for a
	// secret that it read on this machine, before anything that holds the secret is relayed.
	MaskSignIn(values ...string)
	// PutSignIn stores a sign-in that the machine read. The request holds a secret.
	PutSignIn(ctx context.Context, request *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error)
}

// SignInEmitter numbers one report of an attempt. It returns after the report has a durable number,
// or when it cannot get one.
type SignInEmitter func(context.Context, *linkv1.Event) (uint64, error)

// signInAttempts holds the attempts that run on this machine.
type signInAttempts struct {
	mu      sync.Mutex
	running map[string]*signInAttempt
	// limit bounds one attempt. Zero means signInAttemptLimit. Tests shorten it.
	limit time.Duration
}

// signInAttempt is one attempt that runs. Its inputs wait in order in input until the terminal's
// writer takes them.
type signInAttempt struct {
	cancel   context.CancelCauseFunc
	terminal bool
	input    chan *linkv1.SignInInput

	mu   sync.Mutex
	next uint64
	held map[uint64]*linkv1.SignInInput
}

// BeginSignIn starts an attempt and returns the outcome of its command at once: done when the
// attempt began, or when an attempt of the same identifier runs already. The attempt reports its
// output and its end through emit, on the runner's own context.
func (r *Runner) BeginSignIn(request *linkv1.BeginSignIn, emit SignInEmitter) linkv1.CommandOutcome {
	if !validSignInBegin(request) || r.opts.SignInStore == nil || emit == nil {
		return actionFailed
	}
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return actionFailed
	}
	r.workers.Add(1)
	r.mu.Unlock()
	id := request.GetAttemptId()
	ctx, cancel := context.WithCancelCause(r.ctx)
	attempt := &signInAttempt{
		cancel: cancel, terminal: request.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL,
		input: make(chan *linkv1.SignInInput, signInHeldInputs), next: 1, held: make(map[uint64]*linkv1.SignInInput),
	}
	attempts := &r.signInAttempts
	attempts.mu.Lock()
	_, running := attempts.running[id]
	full := len(attempts.running) >= signInAttemptsAtOnce
	if !running && !full {
		if attempts.running == nil {
			attempts.running = make(map[string]*signInAttempt)
		}
		attempts.running[id] = attempt
	}
	limit := cmp.Or(attempts.limit, signInAttemptLimit)
	attempts.mu.Unlock()
	if running || full {
		cancel(nil)
		r.workers.Done()
		if running {
			return actionDone
		}
		return actionFailed
	}
	go func() {
		defer r.workers.Done()
		outcome, message := r.runSignIn(ctx, limit, attempt, request, emit)
		attempts.mu.Lock()
		delete(attempts.running, id)
		attempts.mu.Unlock()
		cancel(nil)
		if r.ctx.Err() != nil {
			// The client stops. The server ends the attempt at its expiry.
			return
		}
		_, _ = emit(r.ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SignInFinished{
			SignInFinished: &linkv1.SignInFinished{AttemptId: id, Outcome: outcome, ErrorMessage: message},
		}})
	}()
	return actionDone
}

// SignInInput hands the owner's keys to the program of a running terminal attempt, in the order of
// their sequence. An input whose sequence was taken already is done again; one after a gap waits
// for the gap.
func (r *Runner) SignInInput(request *linkv1.SignInInput) linkv1.CommandOutcome {
	if !ValidSignInInput(request) {
		return actionFailed
	}
	attempt := r.signInAttempts.find(request.GetAttemptId())
	if attempt == nil || !attempt.terminal || !attempt.accept(request) {
		return actionFailed
	}
	return actionDone
}

// ValidSignInInput checks the ordered input shape at both the client link and the runner.
func ValidSignInInput(request *linkv1.SignInInput) bool {
	if sequence := request.GetSequence(); sequence == 0 || sequence > 1<<63-1 {
		return false
	}
	cols, rows := request.GetCols(), request.GetRows()
	data := request.GetData()
	if len(data) == 0 {
		return !request.GetAuthorizationCode() && cols >= 10 && cols <= 500 && rows >= 5 && rows <= 300
	}
	if len(data) > signInInputLimit || cols != 0 || rows != 0 {
		return false
	}
	return !request.GetAuthorizationCode() ||
		len(data) > 1 && data[len(data)-1] == '\r' && !bytes.ContainsAny(data[:len(data)-1], "\r\n")
}

// CancelSignIn ends a running attempt, which then reports itself cancelled. An attempt that does not
// run is already ended, so its cancellation is done too.
func (r *Runner) CancelSignIn(request *linkv1.CancelSignIn) linkv1.CommandOutcome {
	if attempt := r.signInAttempts.find(request.GetAttemptId()); attempt != nil {
		attempt.cancel(errSignInCancelled)
	}
	return actionDone
}

func (a *signInAttempts) find(id string) *signInAttempt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running[id]
}

// accept queues the input of sequence, and every held input that follows it without a gap.
func (a *signInAttempt) accept(input *linkv1.SignInInput) bool {
	sequence := input.GetSequence()
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case sequence < a.next:
		return true
	case sequence > a.next:
		if sequence-a.next > signInHeldInputs || len(a.held) >= signInHeldInputs {
			return false
		}
		if _, ok := a.held[sequence]; !ok {
			a.held[sequence] = proto.CloneOf(input)
		}
		return true
	}
	if !a.queue(proto.CloneOf(input)) {
		return false
	}
	a.next++
	for {
		waiting, ok := a.held[a.next]
		if !ok || !a.queue(waiting) {
			return true
		}
		delete(a.held, a.next)
		a.next++
	}
}

func (a *signInAttempt) queue(input *linkv1.SignInInput) bool {
	select {
	case a.input <- input:
		return true
	default:
		return false
	}
}

// validSignInBegin accepts the attempts of sprint A: the terminal method and the method of an
// existing folder, for Claude Code. A login folder is absolute and clean, and only an existing
// folder names one.
func validSignInBegin(request *linkv1.BeginSignIn) bool {
	if request.GetHarness() == cursorHarness {
		return validSignInID(request.GetSignInId()) && request.GetAttemptId() != "" &&
			request.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL && request.LoginFolder == nil
	}
	if request.GetHarness() == codexHarness {
		// Sprint B adds the attempts of Codex (signin_codex.go).
		return validCodexSignInBegin(request)
	}
	if request.GetHarness() != claudeHarness && request.GetHarness() != antigravityHarness || request.GetAttemptId() == "" || request.GetSignInId() == "" {
		return false
	}
	switch request.GetMethod() {
	case linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL:
		return request.LoginFolder == nil
	case linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER:
		folder := request.GetLoginFolder()
		return request.LoginFolder == nil || filepath.IsAbs(folder) && filepath.Clean(folder) == folder
	default:
		return false
	}
}

// runSignIn runs one attempt within limit and returns its outcome. A stored sign-in wins over every
// later failure. A cancellation and the end of the time follow, and then the method's own outcome.
func (r *Runner) runSignIn(ctx context.Context, limit time.Duration, attempt *signInAttempt, request *linkv1.BeginSignIn, emit SignInEmitter) (linkv1.SignInOutcome, string) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var outcome linkv1.SignInOutcome
	var message string
	switch {
	case request.GetHarness() == codexHarness:
		outcome, message = r.codexSignIn(ctx, limit, request, emit)
	case request.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL:
		outcome = r.terminalSignIn(ctx, limit, attempt, request, emit)
		switch outcome {
		case linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING:
			message = "The sign-in program is unavailable on this machine."
		case linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER:
			message = "The sign-in program ended before it could save the sign-in."
		}
	case request.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER:
		if request.GetHarness() == antigravityHarness {
			outcome = r.importAntigravitySignIn(ctx, request)
		} else {
			outcome = r.folderSignIn(ctx, request)
		}
	}
	switch {
	case outcome == linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN:
		return outcome, ""
	case errors.Is(context.Cause(ctx), errSignInCancelled):
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_CANCELLED, ""
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_EXPIRED, ""
	case outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_UNSPECIFIED:
		return outcome, r.opts.Filter.diagnostic(message)
	default:
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER, ""
	}
}

// terminalSignIn runs the harness's login command under the guard in a pseudo-terminal and a new
// harness folder. The description work folder and journal allow recovery to prove that the group
// is gone after a crash.
func (r *Runner) terminalSignIn(ctx context.Context, limit time.Duration, attempt *signInAttempt, request *linkv1.BeginSignIn, emit SignInEmitter) linkv1.SignInOutcome {
	env := r.signInEnvironment()
	harness := request.GetHarness()
	var launch adapterLaunch
	if harness == cursorHarness || harness == antigravityHarness {
		var err error
		if r.opts.Launch != nil {
			// Paired checks supply a verified stand-in here, as they do for descriptions.
			launch, err = r.opts.Launch(ctx, "", &linkv1.StartAgent{Harness: harness})
		} else if resolve := r.resolver(harness); resolve != nil {
			launch, err = resolve(ctx, false)
		}
		if err != nil || launch.Program == "" {
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING
		}
		launch.Harness = harness
		if harness == antigravityHarness {
			required := antigravityGoogleFiles | antigravityGoogleTerminal
			if launch.AntigravityAuth&required != required {
				return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING
			}
			launch.Args = []string{"acp", "--login", "--disable-telemetry"}
		} else {
			launch.Args = []string{"login"}
		}
	} else {
		var ok bool
		launch, ok = signInProgramLaunch(env)
		if !ok {
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING
		}
	}
	master, terminal, err := pty.Open()
	if err != nil {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	defer terminal.Close()
	if harness == antigravityHarness && disableAntigravityEcho(terminal) != nil {
		_ = master.Close()
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	// The slave's size is the terminal's size. Setting it on the master would make the master's
	// reads blocking for good.
	_ = pty.Setsize(terminal, &pty.Winsize{Rows: signInTerminalRows, Cols: signInTerminalColumns})
	start := r.opts.StartGuard
	if start == nil {
		start = startGuard
	}
	var home string
	d := describer{
		harness: harness, stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: env,
		filter: r.opts.Filter, startupLimit: r.opts.GuardStartupLimit,
		start: func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
			spec.Terminal = terminal
			if spec.Launch.SignIn != nil {
				home = spec.Launch.SignIn.Home
			}
			process, err := start(ctx, spec)
			// The program holds its own copy. Without the client's, the terminal reports the end of
			// the program to its reader.
			_ = terminal.Close()
			return process, err
		},
	}
	conversation := &signInConversation{
		runner: r, request: request, attempt: attempt, master: master,
		relay: signInRelay{attempt: request.GetAttemptId(), emit: emit}, readDone: make(chan struct{}),
	}
	outcome := linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	var captured antigravityPair
	err = d.guarded(ctx, launch, limit, func(ctx context.Context, _ *guardProcess, _ *os.File) error {
		if harness == antigravityHarness {
			conversation.runAntigravity(ctx, home)
			captured, _ = readAntigravityPair(home, filepath.Join(home, ".config"))
		} else if harness == cursorHarness {
			outcome = conversation.runCursor(ctx, home)
		} else {
			outcome = conversation.run(ctx)
		}
		return nil
	})
	conversation.close()
	if err == nil && captured.valid() {
		outcome = r.verifyAntigravitySignIn(ctx, request, captured)
	}
	if errors.Is(err, errGuardAdapter) {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING
	}
	return outcome
}

// signInConversation is the client's side of the terminal of one attempt.
type signInConversation struct {
	runner  *Runner
	request *linkv1.BeginSignIn
	attempt *signInAttempt
	master  *os.File
	relay   signInRelay
	code    keeperFilter

	readStarted bool
	readDone    chan struct{}
	stopWrite   chan struct{}
}

func (c *signInConversation) startIO(ctx context.Context) <-chan []byte {
	pieces := make(chan []byte)
	c.readStarted = true
	go func() {
		defer close(c.readDone)
		defer close(pieces)
		buffer := make([]byte, signInReadSize)
		for {
			n, err := c.master.Read(buffer)
			if n > 0 {
				select {
				case pieces <- bytes.Clone(buffer[:n]):
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	c.stopWrite = make(chan struct{})
	go c.write()
	return pieces
}

// run reads the program's output until the program ends, the attempt ends, or the grace after the
// stored token runs out. It returns the outcome of the program.
func (c *signInConversation) run(ctx context.Context) linkv1.SignInOutcome {
	pieces := c.startIO(ctx)
	stream := c.runner.opts.Filter.NewText()
	var scanner claudeTokenScanner
	var address claudeSignInAddress
	code := keeperText{filter: &c.code}
	outcome := linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	var grace <-chan time.Time
	for {
		var piece []byte
		var open bool
		select {
		case <-ctx.Done():
			return outcome
		case <-grace:
			return outcome
		case piece, open = <-pieces:
		}
		final := !open
		relayed, token := scanner.push(piece, final)
		if token != "" {
			// The filter learns the token before any output that holds it is screened (rule 74).
			c.runner.opts.SignInStore.MaskSignIn(token)
			outcome = c.store(ctx, token)
			timer := time.NewTimer(signInTokenGrace)
			defer timer.Stop()
			grace = timer.C
		}
		text := stream.Push(relayed)
		if final {
			text += stream.Flush()
		}
		text = code.Push([]byte(text))
		if final {
			text += code.Flush()
		}
		c.relay.sendOutput(ctx, text, address.push(text))
		if final {
			return outcome
		}
	}
}

// write hands the owner's keys to the program in their order.
func (c *signInConversation) write() {
	for {
		select {
		case input := <-c.attempt.input:
			if input.GetCols() != 0 {
				c.resize(input.GetCols(), input.GetRows())
				continue
			}
			data := input.GetData()
			if input.GetAuthorizationCode() {
				// An authorization code belongs to this attempt's output only.
				c.code.add([][]byte{data[:len(data)-1]})
			} else if c.request.GetHarness() == antigravityHarness {
				if input := strings.TrimSpace(string(data)); len(input) >= 4 {
					c.runner.opts.SignInStore.MaskSignIn(input)
				}
			}
			if _, err := c.master.Write(data); err != nil {
				return
			}
		case <-c.stopWrite:
			return
		}
	}
}

// resize changes the window without taking the terminal reader out of Go's poller.
func (c *signInConversation) resize(cols, rows uint32) {
	conn, err := c.master.SyscallConn()
	if err == nil {
		_ = conn.Control(func(fd uintptr) {
			_ = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
		})
	}
}

// store stores the token as the sign-in's token, with the attempt that produced it.
func (c *signInConversation) store(ctx context.Context, token string) linkv1.SignInOutcome {
	attempt := c.request.GetAttemptId()
	response, err := c.runner.opts.SignInStore.PutSignIn(ctx, &linkv1.PutSignInRequest{
		SignInId: c.request.GetSignInId(), AttemptId: &attempt,
		Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: token},
	})
	if err != nil || !response.GetStored() {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	return linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN
}

// close ends the writer and closes the terminal after its reader ended. The guard ended the
// program's group, so the reader finds the end of the terminal. A reader that does not end within
// signInReaderWait is left to the close.
func (c *signInConversation) close() {
	if c.stopWrite != nil {
		close(c.stopWrite)
	}
	if c.readStarted {
		timer := time.NewTimer(signInReaderWait)
		select {
		case <-c.readDone:
		case <-timer.C:
		}
		timer.Stop()
	}
	_ = c.master.Close()
}

// signInRelay numbers the masked output of an attempt in pieces, at most signInOutputLimit bytes in
// all. The client keeps no other copy of it. A piece that cannot be numbered ends the relay.
type signInRelay struct {
	attempt string
	emit    SignInEmitter
	offset  uint64
	stopped bool
}

func (o *signInRelay) send(ctx context.Context, text string) {
	o.sendOutput(ctx, text, "")
}

func (o *signInRelay) sendOutput(ctx context.Context, text, address string) {
	if o.stopped || text == "" {
		return
	}
	data := []byte(text)
	room := signInOutputLimit - int(o.offset)
	if room <= 0 {
		o.stopped = true
		return
	}
	data = data[:min(len(data), room)]
	for len(data) > 0 {
		piece := data[:min(len(data), signInPieceLimit)]
		_, err := o.emit(ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SignInOutput{
			SignInOutput: &linkv1.SignInOutput{AttemptId: o.attempt, Offset: o.offset, Data: piece, AuthorizationUrl: address},
		}})
		if err != nil {
			o.stopped = true
			return
		}
		address = ""
		o.offset += uint64(len(piece))
		data = data[len(piece):]
	}
}

// claudeTokenScanner holds the token's entire display until setup-token prints its completion
// message, or exits. Terminal wrapping inserts whitespace and control sequences inside the token.
// Neither a terminal row nor a read boundary ends a credential. The formatted block is redacted
// here because the output filter's exact token spelling cannot match its separated fragments.
type claudeTokenScanner struct {
	held    []byte
	found   bool
	discard bool
}

func (s *claudeTokenScanner) push(piece []byte, final bool) ([]byte, string) {
	if s.discard {
		return nil, ""
	}
	output := append(s.held, piece...)
	if len(s.held) != 0 && len(output) > signInOutputLimit {
		s.held = nil
		s.discard = true
		return []byte("[redacted]"), ""
	}
	s.held = nil
	prefix := []byte(claudeTokenPrefix)
	plain, positions := claudeTokenDisplay(output)
	if index := bytes.Index(plain, prefix); index >= 0 {
		start := positions[index]
		// Bound memory even when a program never completes its token display. Keep all later
		// output private after this refusal, since it can contain more credential fragments.
		if len(output)-start > signInOutputLimit {
			s.discard = true
			return append(output[:start], "[redacted]"...), ""
		}
		plain, offsets := claudeTokenDisplay(output[start:])
		const completion = "Storethistokensecurely."
		end := bytes.Index(plain, []byte(completion))
		completed := end >= 0
		if end < 0 && !final {
			s.held = bytes.Clone(output[start:])
			return output[:start], ""
		}
		var suffix []byte
		if end >= 0 {
			suffix = bytes.Clone(output[start+offsets[end]:])
		} else {
			end = len(plain)
		}
		token := string(plain[:end])
		valid := len(token) >= claudeTokenShortest && validClaudeToken(token)
		// End of input can finish a plain token, but cannot prove that a formatted display
		// was complete when the program was interrupted between terminal rows.
		valid = valid && (completed || bytes.Equal(bytes.TrimSpace(output[start:]), plain))
		for i := range len(token) {
			valid = valid && claudeTokenCharacter(token[i])
		}
		redacted := append(output[:start], "[redacted]\r\n"...)
		if !valid || s.found {
			token = ""
		} else {
			s.found = true
		}
		// A terminal can redraw the completed display in the same read. Screen that suffix
		// too, even after the credential has already been returned once.
		tail, next := s.push(suffix, final)
		redacted = append(redacted, tail...)
		if token == "" {
			token = next
		}
		return redacted, token
	}
	if !final {
		for n := min(len(prefix)-1, len(plain)); n > 0; n-- {
			if bytes.HasSuffix(plain, prefix[:n]) {
				start := positions[len(plain)-n]
				s.held = bytes.Clone(output[start:])
				return output[:start], ""
			}
		}
	}
	return output, ""
}

// claudeTokenDisplay removes terminal formatting and wrapping, retaining each visible byte's
// source offset so that the scanner can replace the whole raw token block. A partial escape
// sequence contributes no bytes; the scanner holds the raw output until the display completes.
func claudeTokenDisplay(raw []byte) (plain []byte, offsets []int) {
	for i := 0; i < len(raw); {
		if raw[i] == 0x1b {
			i++
			if i == len(raw) {
				break
			}
			switch raw[i] {
			case '[':
				i++
				for i < len(raw) {
					ch := raw[i]
					i++
					if ch >= 0x40 && ch <= 0x7e {
						break
					}
				}
			case ']':
				i++
				for i < len(raw) {
					ch := raw[i]
					i++
					if ch == '\a' {
						break
					}
					if ch == 0x1b && i < len(raw) && raw[i] == '\\' {
						i++
						break
					}
				}
			default:
				i++
			}
			continue
		}
		if ch := raw[i]; ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
			plain = append(plain, ch)
			offsets = append(offsets, i)
		}
		i++
	}
	return plain, offsets
}

// claudeTokenCharacter accepts the letters, digits, dashes and underscores of a token.
func claudeTokenCharacter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

// signInEnvironment is the runner's environment for a sign-in program, with a terminal type.
func (r *Runner) signInEnvironment() []string {
	env := r.opts.Env
	if env == nil {
		env = os.Environ()
	}
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, "TERM=") })
	return append(env, "TERM=xterm-256color")
}

// environmentValue returns the last value of name in env.
func environmentValue(env []string, name string) string {
	value := ""
	for _, entry := range env {
		if rest, ok := strings.CutPrefix(entry, name+"="); ok {
			value = rest
		}
	}
	return value
}

// signInProgramLaunch finds `claude` on the search path of env and makes the launch of
// `claude setup-token`. The guard runs the program's resolved file, whose bytes it checks.
func signInProgramLaunch(env []string) (adapterLaunch, bool) {
	for _, dir := range filepath.SplitList(environmentValue(env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(filepath.Join(dir, claudeSignInProgram))
		if err != nil {
			continue
		}
		digest, ok := signInProgramDigest(resolved)
		if !ok {
			continue
		}
		return adapterLaunch{
			Program: resolved, Args: []string{claudeSetupToken}, Harness: claudeHarness,
			Members: map[string][32]byte{resolved: digest},
		}, true
	}
	return adapterLaunch{}, false
}

// signInProgramDigest hashes an executable regular file that only its owner, this user or the
// system, can change. The guard refuses any other.
func signInProgramDigest(path string) ([32]byte, bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return [32]byte{}, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o111 == 0 ||
		stat.Mode&0o022 != 0 || stat.Uid != 0 && int(stat.Uid) != os.Geteuid() {
		return [32]byte{}, false
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return [32]byte{}, false
	}
	return [32]byte(hash.Sum(nil)), true
}

// folderSignIn takes the sign-in that a login folder holds: the owner's `.claude` in the home
// folder, or the folder that the attempt names (rule 66). The client reads `.credentials.json` once,
// makes the filter mask its tokens, and stores the document as this machine's session.
func (r *Runner) folderSignIn(ctx context.Context, request *linkv1.BeginSignIn) linkv1.SignInOutcome {
	folder := request.GetLoginFolder()
	if request.LoginFolder == nil {
		env := r.opts.Env
		if env == nil {
			env = os.Environ()
		}
		home := environmentValue(env, "HOME")
		if !filepath.IsAbs(home) {
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
		}
		folder = filepath.Join(home, ".claude")
	}
	document, secrets, ok := readClaudeCredentials(filepath.Join(folder, claudeCredentialsName))
	if !ok {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	r.opts.SignInStore.MaskSignIn(secrets...)
	attempt := request.GetAttemptId()
	response, err := r.opts.SignInStore.PutSignIn(ctx, &linkv1.PutSignInRequest{
		SignInId: request.GetSignInId(), AttemptId: &attempt,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document},
	})
	if err != nil || !response.GetStored() {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	return linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN
}

// readClaudeCredentials reads a sign-in document of Claude Code: a regular file of one to 32,768
// bytes of JSON whose object claudeAiOauth holds an accessToken. It returns the document and its
// tokens.
func readClaudeCredentials(path string) ([]byte, []string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > claudeSessionLimit {
		return nil, nil, false
	}
	document, err := io.ReadAll(io.LimitReader(file, claudeSessionLimit+1))
	if err != nil || len(document) == 0 || len(document) > claudeSessionLimit {
		return nil, nil, false
	}
	var credentials struct {
		ClaudeAiOauth *struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(document, &credentials) != nil || credentials.ClaudeAiOauth == nil ||
		credentials.ClaudeAiOauth.AccessToken == "" {
		return nil, nil, false
	}
	secrets := []string{credentials.ClaudeAiOauth.AccessToken}
	if refresh := credentials.ClaudeAiOauth.RefreshToken; refresh != "" {
		secrets = append(secrets, refresh)
	}
	return document, secrets, true
}
