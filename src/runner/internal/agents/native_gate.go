package agents

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The hooks of an interactive start (item X2 of docs/specs/2026-12-04-interactive-parity-design.md,
// rules 11, 13 and 21 to 25).
//
// Each hook of the program runs `lgtm-runner hook <kind>` by its full path (rule 25).
// The socket and token come from the environment. The hook reads its input, sends it to the keeper over
// the runner's hook socket, and prints the keeper's answer. The token names the start, so one socket
// serves every interactive start of the runner. Inside a sandbox the socket is the one path of the
// channel that the sandbox shows.
//
// The keeper does three things with a hook:
//
//   - It reads the program's state from it: the session, a prompt, the end of a turn and the end of
//     the session (observe in interactive_session.go).
//   - The hook that runs when the program would show its permission dialog asks the keeper. The
//     keeper reports RequestAsked as the ACP runner does, waits for AnswerRequest, and returns allow
//     or deny with its reason (rule 21). A request that outlives the hook's time limit is denied with
//     a text that says so, and closes with RequestClosed (rule 23).
//   - The hook after a tool call adds waiting messages to the conversation, and the hook at the end
//     of a turn hands over what waits and lets the turn continue (rule 11, native_inbox.go).

// HookRole is the runner's role that a hook of an interactive start runs.
const HookRole = "hook"

// The limits of the hook channel.
const (
	// nativeHookSocketName is the runner's socket of hooks in its own folder, and
	// keeperHookSocketName the socket beside the tools socket inside a keeper, which keeps it short.
	nativeHookSocketName = "hooks.sock"
	keeperHookSocketName = "h.sock"
	// nativeHookConnections bounds the hooks that the runner serves at the same time. A permission
	// hook holds its connection until its answer.
	nativeHookConnections = 64
	// nativeHookReadLimit bounds the reading of one hook's input on the keeper's side.
	nativeHookReadLimit = 10 * time.Second
	// nativeHookAttachLimit bounds the wait of a hook for its session, which the keeper serves once
	// the program's terminal is registered.
	nativeHookAttachLimit = 30 * time.Second
	// nativeHookTokenBytes is the size of a start's hook token before its hexadecimal encoding.
	nativeHookTokenBytes = 32
	// nativeGateTimeout is the time limit that the program gives its permission hook. The pinned
	// program's documentation states no maximum for a command hook's timeout in seconds, so the gate
	// takes one day, the longest wait that a request of the owner sensibly has.
	nativeGateTimeout = 24 * time.Hour
	// nativeGateMargin is how long before the program's own limit the keeper denies a request, so
	// that the program reads the keeper's denial and not its own end of the hook.
	nativeGateMargin = time.Minute
	// nativeToolNameLimit bounds the name of a tool in a request: a tool server's name and its tool's.
	nativeToolNameLimit = 2*requestToolLimit + len("mcp____")
)

// The texts that the program's model reads when the gate denies a request.
const (
	nativeDeniedText   = "LGTM Studio denied this request."
	nativeUnseenText   = "LGTM Studio could not report this request to the owner, so it is denied."
	nativeTooManyText  = "This agent already waits on 16 requests, so this request is denied."
	nativeEndedText    = "This agent's start has ended, so this request is denied."
	nativeOfferedText  = "LGTM Studio cannot give this answer to the request, so it is denied."
	nativeTurnText     = "The turn of this request ended before its answer, so it is denied."
	nativeExpiredStart = "No answer reached this request within its time limit of "
	nativePlanText     = "A plan waits in the terminal."
)

// nativeStopCap is how many times in a row the pinned program lets Stop hooks continue a turn
// without a tool call. The program overrides the next block and ends the turn, so the keeper hands
// over no message at that Stop.
const nativeStopCap = 8

// nativeReceiptLimit bounds the wait for a hook's receipt of the messages in its answer.
const nativeReceiptLimit = 10 * time.Second

var errNativeHookEnded = errors.New("This agent's start has ended, so its hooks no longer reach LGTM Studio.")

// nativeHooks is the runner's socket of hooks and the starts that it serves.
type nativeHooks struct {
	// mu guards the socket's opening and the maps.
	mu       sync.Mutex
	listener net.Listener
	path     string
	slots    chan struct{}
	byToken  map[toolKey]*nativeHookState
	byStart  map[string]*nativeHookState
}

// nativeHookCommand is how a hook of the program reaches its keeper.
type nativeHookCommand struct {
	Program, Socket, Token string
}

// command returns the shell command of one hook. The program runs it with its shell.
func (c nativeHookCommand) command(kind string) string {
	return shellQuote(c.Program) + " " + HookRole + " " + kind
}

// environment supplies the endpoint through the guard's declared environment. The keeper owns
// both values and replaces any entries with the same names before the guard reads them.
func (c nativeHookCommand) environment(source []string) []string {
	declared := AgentEnvironmentVariable + "="
	if source == nil {
		source = os.Environ()
		source = slices.DeleteFunc(source, func(entry string) bool { return strings.HasPrefix(entry, declared) })
	}
	env := make([]string, 0, len(source)+3)
	names := NativeHookSocketVariable + " " + NativeHookTokenVariable
	for _, entry := range source {
		switch {
		case strings.HasPrefix(entry, declared):
			names += " " + strings.TrimPrefix(entry, declared)
		case strings.HasPrefix(entry, NativeHookSocketVariable+"="), strings.HasPrefix(entry, NativeHookTokenVariable+"="):
		default:
			env = append(env, entry)
		}
	}
	return append(env, declared+names, NativeHookSocketVariable+"="+c.Socket, NativeHookTokenVariable+"="+c.Token)
}

// nativeHookRequest is what the hook program sends to the keeper, and nativeHookReply its answer:
// the text that the hook prints, or an error.
type nativeHookRequest struct {
	Token string          `json:"token"`
	Kind  string          `json:"kind"`
	Input json.RawMessage `json:"input"`
}

type nativeHookReply struct {
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
	// Receipt asks the hook program to confirm that it printed the output, which holds messages.
	// The keeper counts them as delivered only on that receipt, and the hook program ends after the
	// keeper's next line, so that their delivery reports precede the program's next hook.
	Receipt bool `json:"receipt,omitempty"`
}

// nativeHookReceipt is the hook program's line after it printed an output that holds messages.
type nativeHookReceipt struct {
	Taken bool `json:"taken"`
}

// nativeHookState is the hook channel of one interactive start: its session once attached, its held
// permission requests and its inbox of messages.
type nativeHookState struct {
	r       *Runner
	l       *lead
	key     toolKey
	command nativeHookCommand
	// attached is closed when the session is set or the state is closed.
	attached chan struct{}
	once     sync.Once

	// mu guards the fields below.
	mu     sync.Mutex
	s      *nativeSession
	closed bool
	// next is the number of the start's last reported request.
	next uint64
	held map[uint64]*nativeHeld
	// inbox holds the messages that wait for a hook of the running turn, ordered by item
	// (native_inbox.go). delivered names the items that a hook took, so that a message is handed
	// over once.
	inbox     []*nativeMessage
	delivered map[uint64]bool
	// reserved holds the messages of a hook's answer until the hook program confirms them.
	reserved map[uint64]*nativeMessage
	// blocks counts the continuations of the turn in a row since the last tool call: the Stop
	// hooks whose hand-over the hook program confirmed.
	blocks int
	// epoch is the turn identity: it changes at every start and end of a turn that a hook shows. A
	// message waits only for the identity under which it was admitted.
	epoch uint64
	// owed names the delivered items whose report has not gone out. A turn's end waits for them.
	owed map[uint64]bool
	// repeated names the items whose hand-over ended without a receipt and that left with their
	// turn. Their next Prompt says that it may be a repeat.
	repeated map[uint64]bool
}

// nativeHeld is one permission request that waits for its answer: its turn and the time when the
// gate denies it.
type nativeHeld struct {
	number   uint64
	turn     nativeGateTurn
	deadline time.Time
	call     nativeGateCall
	gone     <-chan struct{}
	// toolDone closes when the program moves on from the call outside the permission hook.
	toolDone chan struct{}
	// expired is the denial's text after the deadline.
	expired string
	// answer receives the decision once.
	answer chan nativeVerdict
}

// nativeVerdict is a decision for the program: allow, or deny with the text that its model reads.
type nativeVerdict struct {
	allow   bool
	message string
}

// hookProgram returns the runner program that the hooks run.
func (r *Runner) hookProgram() (string, error) {
	program := r.opts.HelperExecutable
	if program == "" {
		var err error
		if program, err = os.Executable(); err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(program) || strings.ContainsAny(program, "\x00\n") {
		return "", errGuardAdapter
	}
	return program, nil
}

// bindNativeHooks gives an interactive start its hook channel: the agent supervisor's socket, opened at the
// first such start, and a token of the start. The plan's hooks run the runner program with both,
// and a sandboxed launch shows the socket. The caller closes the state when the start does not run.
func (r *Runner) bindNativeHooks(l *lead, plan *nativePlan) (*nativeHookState, error) {
	program, err := r.hookProgram()
	if err != nil {
		return nil, acpSetupFailed
	}
	socket, err := r.openHookSocket()
	if err != nil {
		return nil, acpSetupFailed
	}
	if strings.ContainsAny(socket, "\x00\n") {
		return nil, acpSetupFailed
	}
	var raw [nativeHookTokenBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, acpSetupFailed
	}
	token := hex.EncodeToString(raw[:])
	if mask := r.opts.maskAntigravity; mask != nil {
		// The keeper uses this callback to add secrets to the start's output filter.
		mask(token)
	} else if r.opts.SignInStore != nil {
		r.opts.SignInStore.MaskSignIn(token)
	}
	command := nativeHookCommand{Program: program, Socket: socket, Token: token}
	state := &nativeHookState{
		r: r, l: l, key: keyOfSecret(token), command: command, attached: make(chan struct{}),
		next: r.opts.requestsBefore,
	}
	r.hooks.mu.Lock()
	if r.hooks.byToken == nil {
		r.hooks.byToken = make(map[toolKey]*nativeHookState)
		r.hooks.byStart = make(map[string]*nativeHookState)
	}
	if earlier := r.hooks.byStart[l.id]; earlier != nil {
		delete(r.hooks.byToken, earlier.key)
	}
	r.hooks.byToken[state.key] = state
	r.hooks.byStart[l.id] = state
	r.hooks.mu.Unlock()
	plan.hook = command
	if box := plan.launch.Sandbox; box != nil {
		shown := *box
		shown.HookSocket = socket
		plan.launch.Sandbox = &shown
	}
	return state, nil
}

// hookStateOf returns the hook channel of a start, or nil.
func (r *Runner) hookStateOf(start string) *nativeHookState {
	r.hooks.mu.Lock()
	defer r.hooks.mu.Unlock()
	return r.hooks.byStart[start]
}

// attach serves the start's hooks on its session. When the program's group is gone, the held
// requests and the waiting messages end, and the token no longer works.
func (h *nativeHookState) attach(s *nativeSession) {
	h.mu.Lock()
	h.s = s
	h.mu.Unlock()
	h.once.Do(func() { close(h.attached) })
	h.r.workers.Go(func() {
		select {
		case <-s.exited:
		case <-h.r.ctx.Done():
		}
		h.close()
	})
}

// close retires the start's token, denies its held requests and ends its waiting messages.
func (h *nativeHookState) close() {
	r := h.r
	r.hooks.mu.Lock()
	if r.hooks.byToken[h.key] == h {
		delete(r.hooks.byToken, h.key)
	}
	if r.hooks.byStart[h.l.id] == h {
		delete(r.hooks.byStart, h.l.id)
	}
	r.hooks.mu.Unlock()
	h.mu.Lock()
	h.closed = true
	held := h.held
	h.held = nil
	inbox := h.inbox
	h.inbox = nil
	h.mu.Unlock()
	h.once.Do(func() { close(h.attached) })
	for _, request := range held {
		request.answer <- nativeVerdict{message: nativeEndedText}
	}
	for _, m := range inbox {
		m.place(nativeEnded)
	}
}

// session waits until the start's session is attached, and returns it.
func (h *nativeHookState) session(ctx context.Context) (*nativeSession, error) {
	timer := time.NewTimer(nativeHookAttachLimit)
	defer timer.Stop()
	select {
	case <-h.attached:
	case <-timer.C:
		return nil, errNativeHookEnded
	case <-ctx.Done():
		return nil, errNativeHookEnded
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.s == nil {
		return nil, errNativeHookEnded
	}
	return h.s, nil
}

// openHookSocket listens on the runner's hook socket once and serves it until the runner stops.
func (r *Runner) openHookSocket() (string, error) {
	r.hooks.mu.Lock()
	defer r.hooks.mu.Unlock()
	if r.hooks.listener != nil {
		return r.hooks.path, nil
	}
	path := filepath.Join(r.dir, nativeHookSocketName)
	if r.opts.toolsSocket != "" {
		path = filepath.Join(filepath.Dir(r.opts.toolsSocket), keeperHookSocketName)
	}
	// A socket of an earlier run of this runner is stale: the state folder has one runner.
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return "", errGuardJournal
		}
		if err := os.Remove(path); err != nil {
			return "", err
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		_ = listener.Close()
		return "", errRunnerStopping
	}
	r.hooks.listener, r.hooks.path = listener, path
	r.hooks.slots = make(chan struct{}, nativeHookConnections)
	r.workers.Go(func() { r.serveHooks(listener) })
	r.mu.Unlock()
	return path, nil
}

func (r *Runner) serveHooks(listener net.Listener) {
	stop := context.AfterFunc(r.ctx, func() { _ = listener.Close() })
	defer stop()
	defer listener.Close()
	var hooks sync.WaitGroup
	defer hooks.Wait()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if r.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		select {
		case r.hooks.slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		hooks.Go(func() {
			defer func() { <-r.hooks.slots }()
			r.serveHook(conn)
		})
	}
}

// serveHook reads one hook's input, applies it, and writes the text that the hook prints.
func (r *Runner) serveHook(conn net.Conn) {
	// The gate's time limit counts from the hook's start, which its connection marks.
	entered := time.Now()
	defer conn.Close()
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetReadDeadline(time.Now().Add(nativeHookReadLimit))
	reader := bufio.NewReaderSize(conn, 64<<10)
	line, err := readHookLine(reader)
	var request nativeHookRequest
	if err != nil || json.Unmarshal(line, &request) != nil || !validToolsSecret(request.Token) || !json.Valid(request.Input) {
		writeHookReply(conn, nativeHookReply{Error: "The hook's input could not be read."})
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	r.hooks.mu.Lock()
	state := r.hooks.byToken[keyOfSecret(request.Token)]
	r.hooks.mu.Unlock()
	if state == nil {
		writeHookReply(conn, nativeHookReply{Error: errNativeHookEnded.Error()})
		return
	}
	s, err := state.session(ctx)
	if err != nil {
		writeHookReply(conn, nativeHookReply{Error: err.Error()})
		return
	}
	// After its input, the hook program sends only its receipt of messages. Its end, for example
	// when the program cancels a hook, ends the read.
	gone := make(chan struct{})
	receipt := make(chan []byte, 1)
	go func() {
		if line, err := readHookLine(reader); err == nil {
			receipt <- line
		}
		close(gone)
	}()
	output, taken, stopped := state.apply(ctx, s, request.Input, gone, entered)
	if len(taken) == 0 {
		writeHookReply(conn, nativeHookReply{Output: output})
		return
	}
	// The messages count as delivered once the hook program printed them. Until then they are
	// owed: a later hook or the next prompt gets them.
	if !writeHookReply(conn, nativeHookReply{Output: output, Receipt: true}) {
		state.restore(taken)
		return
	}
	timer := time.NewTimer(nativeReceiptLimit)
	defer timer.Stop()
	select {
	case <-gone:
	case <-timer.C:
	}
	var confirmed nativeHookReceipt
	select {
	case line := <-receipt:
		if json.Unmarshal(line, &confirmed) == nil && confirmed.Taken {
			state.commit(ctx, taken, stopped)
			writeHookReply(conn, nativeHookReply{})
			return
		}
	default:
	}
	state.restore(taken)
}

// readHookLine reads one line of at most twice the hook limit: the input inside its JSON frame.
func readHookLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > 2*nativeHookLimit {
			return nil, errACPFrame
		}
		switch {
		case err == nil:
			return bytes.TrimSuffix(line, []byte("\n")), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

// writeHookReply writes one line to the hook program and reports whether it was written.
func writeHookReply(conn net.Conn, reply nativeHookReply) bool {
	data, err := json.Marshal(reply)
	if err != nil {
		return false
	}
	_ = conn.SetWriteDeadline(time.Now().Add(nativeHookReadLimit))
	_, err = conn.Write(append(data, '\n'))
	return err == nil
}

// apply applies one hook of the program and returns the text that the hook prints, with the
// messages that the text holds and whether the text continues the turn at its Stop. The hook's own
// event name decides, and the kind of its command only shapes the hook program's own failure.
func (h *nativeHookState) apply(ctx context.Context, s *nativeSession, input json.RawMessage, gone <-chan struct{}, entered time.Time) (string, []*nativeMessage, bool) {
	var head struct {
		Event   string `json:"hook_event_name"`
		Session string `json:"session_id"`
		Prompt  string `json:"prompt_id"`
	}
	_ = json.Unmarshal(input, &head)
	if s.retiredSession(head.Session) {
		// A late hook of a session that the owner's clear retired decides and settles nothing
		// (finding 5 of the review of x8). The program asks the owner in its own dialog then.
		return "", nil, false
	}
	// This hook describes a child, not a change of the parent's model.
	if head.Event == "SubagentStart" {
		s.transcriptMu.Lock()
		defer s.transcriptMu.Unlock()
		session := s.id
		if s.transcript != nil && s.transcript.session != "" {
			session = s.transcript.session
		}
		if turn := s.currentTranscriptTurn(); !s.hooksEnded && turn != nil && head.Session == session {
			s.flushTranscriptText(turn)
			s.transcriptToolRevision(s.transcriptSender(turn), &visibleOutput{
				toolKey: sha256.Sum256([]byte(newOutputItem())), title: helperStartedTitle, hasTitle: true, status: linkv1.ToolStatus_TOOL_STATUS_COMPLETED})
		}
		return "", nil, false
	}
	if s.policy != nil {
		var observed nativeTranscriptHook
		if json.Unmarshal(input, &observed) != nil {
			return stopBlockOutput("The model observation is invalid."), nil, false
		}
		err := s.recordModelPolicy(observed.Model, observed.Effort.Level)
		if err == nil && head.Event != "SessionStart" {
			err = s.checkModelPolicy()
		}
		if err != nil {
			s.endAgent(linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
			return stopBlockOutput("The observed model differs from this assignment. Start a newly resolved session."), nil, false
		}
	}
	switch head.Event {
	case "PermissionRequest":
		// A hook of a tool call after an unblocked Stop belongs to the turn that the program
		// started from its queue, so the earlier turn ends now, with its transcript.
		s.turnStartedFromQueue()
		return h.gate(ctx, s, input, gone, entered), nil, false
	case "PostToolUse", "PostToolUseFailure", "Stop", "StopFailure":
		// Match the prompt before taking inbox messages or confirming a queued
		// delivery. A late hook can arrive after the next prompt has opened.
		// Keep the turn fixed until the hook's effects have been applied.
		s.transcriptMu.Lock()
		defer s.transcriptMu.Unlock()
		if s.hooksEnded || s.transcript != nil && s.transcript.sessions[head.Session] {
			return "", nil, false
		}
		if head.Prompt != "" && (slices.Contains(s.endedIDs, head.Prompt) ||
			s.transcript != nil && s.transcript.end != nil && s.transcript.end.signal.promptID == head.Prompt) {
			// Do not force an unrelated Stop to settle before its transcript.
			return "", nil, false
		}
		s.flushTranscriptEnd(true)
		if !s.stopNamesTurn(head.Prompt) {
			return "", nil, false
		}
	}
	switch head.Event {
	case "PostToolUse", "PostToolUseFailure":
		h.finishTerminalPermission(input)
		// A tool call resets the program's count of continued turns, whether it ran or failed.
		h.mu.Lock()
		h.blocks = 0
		h.mu.Unlock()
		// A delivery of the keeper whose Return came before this tool result may be delivered
		// beside it, and the transcript's record of that corroborates its queued prompt's hook.
		s.toolResultArrived()
		// The program delivers prompts that it queued during the turn beside a tool result. The
		// transcript's record of each names it, and the keeper settles only those (absorbQueued).
		if head.Event == "PostToolUseFailure" {
			return "", nil, false
		}
		taken, text := h.take(s, false)
		return postToolOutput(text), taken, false
	case "Stop":
		// What waits is handed over, and the turn continues. The turn ends at the next Stop. At the
		// program's cap of continuations nothing is handed over, and the turn ends.
		if taken, text := h.take(s, true); text != "" {
			return stopBlockOutput(text), taken, true
		}
	}
	if signal, ok := s.adapter.signal(input); ok {
		switch signal.kind {
		case nativeSignalPrompt, nativeSignalIdle, nativeSignalFailed:
			// A message belongs to the turn that ran when it came. A turn's start or end begins a
			// new turn identity and hands back what still waits, and the server keeps it for its
			// next Prompt. A new prompt also resets the program's count of continued turns. The
			// session applies these hooks whatever session they name (observe), because the program
			// takes a new identifier when the owner clears the conversation, so the identity
			// changes with them. A prompt that the program queues while a turn runs changes no
			// turn: the running turn keeps what waits for it.
			if signal.kind != nativeSignalPrompt {
				s.stopArrived()
			}
			if signal.kind != nativeSignalPrompt || !s.turnRunning() {
				h.turnChanged(signal.kind == nativeSignalPrompt)
			}
		}
		// The hook returns once its signal has its place in the order of the transcript. The end
		// of a turn is reported when the transcript has settled (flushTranscriptEnd).
		if head.Event == "Stop" || head.Event == "StopFailure" {
			s.readTranscriptHook(input, signal)
		} else {
			s.observeHook(input, signal)
		}
	}
	return "", nil, false
}

// nativePermissionInput is what the gate reads of a PermissionRequest hook's input.
type nativePermissionInput struct {
	Session string           `json:"session_id"`
	Prompt  string           `json:"prompt_id"`
	Tool    string           `json:"tool_name"`
	Input   json.RawMessage  `json:"tool_input"`
	Server  *nativeMCPServer `json:"mcp_server"`
	Cwd     string           `json:"cwd"`
}

// PermissionRequest has no tool-use identifier. A completion can only identify a pending call
// when the session, prompt, tool and input match exactly one request. PostToolUse and
// PostToolUseFailure carry the same four values as the permission hook of their call.
type nativeGateCall struct {
	session, prompt, tool, input string
}

func (hook nativePermissionInput) call() nativeGateCall {
	var input bytes.Buffer
	if hook.Session == "" || hook.Prompt == "" || hook.Tool == "" || json.Compact(&input, hook.Input) != nil {
		return nativeGateCall{}
	}
	return nativeGateCall{session: hook.Session, prompt: hook.Prompt, tool: hook.Tool, input: input.String()}
}

// finishTerminalPermission ends the wait of the one held request whose call the program reports
// as run: the owner allowed it in the program's own dialog (contradiction 3 of the findings of
// issue 1913). A request that the card answered is no longer held when its tool completes.
func (h *nativeHookState) finishTerminalPermission(input json.RawMessage) {
	var hook nativePermissionInput
	if json.Unmarshal(input, &hook) != nil {
		return
	}
	call := hook.call()
	if call.session == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var matched *nativeHeld
	for _, held := range h.held {
		if held.call == call {
			if matched != nil {
				return
			}
			matched = held
		}
	}
	if matched != nil {
		select {
		case <-matched.toolDone:
		default:
			close(matched.toolDone)
		}
	}
}

// nativeMCPServer is the tool server of a tool, which the pinned program names as an object.
type nativeMCPServer struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// nativeGateTurn is the identity of the turn that is open in the program: the number of a turn of
// the keeper, or the identifier of the transcript reports of a turn that the owner typed, which has
// no number in the keeper (rule 15). The zero value says that no turn is open, so the end of an
// owner's turn changes the identity as the end of a keeper's turn does.
type nativeGateTurn struct {
	number   uint64
	terminal string
}

// open says whether the identity names a turn.
func (t nativeGateTurn) open() bool {
	return t != nativeGateTurn{}
}

// takes says whether a message that the server steers into its turn of the given number belongs to
// the turn. The server numbers a turn that the owner typed and steers only into the turn that it
// holds as running, so such a turn takes the message.
func (t nativeGateTurn) takes(turn uint64) bool {
	return t.terminal != "" || t.number != 0 && t.number == turn
}

// steerTurnLocked returns the identity of the open turn that a message belongs to, or the zero
// value. A turn whose Stop arrived takes no message, also while its end waits for the transcript:
// the program may run its next turn already. Runner.mu.
func (s *nativeSession) steerTurnLocked() nativeGateTurn {
	if t := s.turn; t != nil && t.stopped {
		return nativeGateTurn{}
	}
	return s.gateTurnLocked()
}

// stopArrived marks the running turn as stopped before the Stop changes the turn identity, so that a
// Steer that read the new identity finds the turn closed.
func (s *nativeSession) stopArrived() {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	if t := s.turn; t != nil && t.submitted {
		t.stopped = true
	}
}

// gateTurnLocked returns the identity of the open turn that a request or a message belongs to, or
// the zero value. Runner.mu.
func (s *nativeSession) gateTurnLocked() nativeGateTurn {
	t := s.turn
	if t == nil || !t.submitted || t.cancelled {
		return nativeGateTurn{}
	}
	if t.owned() {
		return nativeGateTurn{terminal: t.transcript.terminalID}
	}
	return nativeGateTurn{number: t.t.number}
}

// gate holds a permission request of the program for the owner, as the ACP runner does, and
// returns the answer as the hook's decision. A request that the gate cannot describe, or that comes
// while no turn is open in the program, gets no decision, so the program shows its own dialog.
//
// The time limit counts from the hook's start. The report of the request runs beside the wait, so
// that a report held in a full buffer does not hold the denial past the program's own limit.
func (h *nativeHookState) gate(ctx context.Context, s *nativeSession, input json.RawMessage, gone <-chan struct{}, entered time.Time) string {
	r, l := h.r, h.l
	var hook nativePermissionInput
	if json.Unmarshal(input, &hook) != nil {
		return ""
	}
	permission, ok := nativePermission(hook, nativeAgentFolder(l.checkout.Dir))
	if !ok {
		return ""
	}
	if s.transcript != nil && s.currentTranscriptTurn() == nil {
		// An owner shell command has a transcript but no UserPromptSubmit hook.
		s.transcriptMu.Lock()
		s.drainTranscript(s.currentTranscriptTurn())
		s.transcriptMu.Unlock()
	}
	// A turn that the owner typed is a turn of the gate too (rule 15). The server numbers it, so
	// the request names it by the identifier of its transcript reports.
	r.mu.Lock()
	turn := s.gateTurnLocked()
	r.mu.Unlock()
	if !turn.open() {
		return ""
	}
	var terminalTurn *string
	if turn.terminal != "" {
		terminalTurn = proto.String(turn.terminal)
	}
	described := &acpSession{harness: claudeHarness, filter: r.opts.Filter, dir: l.checkout.Dir}
	asked, _ := described.describePermission(permission, requestCall{}, linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED)
	if asked == nil {
		return ""
	}
	limit := r.opts.nativeGateLimit
	if limit <= 0 {
		limit = nativeGateTimeout - nativeGateMargin
	}
	expired := nativeExpiredStart + durationText(limit) + ", so it is denied."

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return permissionDenyOutput(nativeEndedText)
	}
	if len(h.held) >= requestHeldLimit {
		h.mu.Unlock()
		return permissionDenyOutput(nativeTooManyText)
	}
	h.next++
	held := &nativeHeld{number: h.next, turn: turn, deadline: entered.Add(limit), expired: expired,
		call: hook.call(), gone: gone, toolDone: make(chan struct{}), answer: make(chan nativeVerdict, 1)}
	if h.held == nil {
		h.held = make(map[uint64]*nativeHeld)
	}
	h.held[held.number] = held
	h.mu.Unlock()

	report := &linkv1.RequestAsked{
		AgentId: l.agent, StartId: l.id, RunId: l.run, Turn: turn.number, TerminalTurnId: terminalTurn, Request: held.number,
		Body: &linkv1.RequestAsked_Permission{Permission: asked},
	}
	fitRequestAsked(report)
	reported := make(chan struct{})
	var reportErr error
	r.workers.Go(func() {
		reportErr = h.report(s, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RequestAsked{RequestAsked: report}})
		close(reported)
	})
	// closedAs ends the request on the server once its report went out. The decision is the
	// owner's answer in the program's own dialog, when a report of the program told it.
	closedAs := func(decision *linkv1.RequestDecision) {
		if !h.release(held.number) {
			return
		}
		r.workers.Go(func() {
			<-reported
			if reportErr == nil {
				_ = h.report(s, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RequestClosed{
					RequestClosed: &linkv1.RequestClosed{
						AgentId: l.agent, StartId: l.id, RunId: l.run, Request: held.number, TerminalDecision: decision,
					},
				}})
			}
		})
	}
	closed := func() { closedAs(nil) }
	timer := time.NewTimer(time.Until(held.deadline))
	defer timer.Stop()
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	waitReport := (<-chan struct{})(reported)
	for {
		select {
		case verdict := <-held.answer:
			return permissionOutput(verdict.allow, verdict.message)
		case <-waitReport:
			waitReport = nil
			if reportErr != nil && h.release(held.number) {
				return permissionDenyOutput(nativeUnseenText)
			}
			continue
		case <-ticker.C:
			// A request belongs to its turn: a cancelled or ended turn retires it.
			r.mu.Lock()
			current := s.gateTurnLocked()
			r.mu.Unlock()
			if current == held.turn {
				continue
			}
			closed()
			if verdict, ok := h.lateVerdict(held); ok {
				return permissionOutput(verdict.allow, verdict.message)
			}
			return permissionDenyOutput(nativeTurnText)
		case <-timer.C:
			closed()
		case <-gone:
			// The program ended the hook: the turn was interrupted, or the program closed.
			closed()
			return ""
		case <-held.toolDone:
			// The owner allowed the call in the program's own dialog, and the program ran the tool
			// while this hook waited. The pinned program neither ends the hook nor runs another
			// hook when the owner refuses there: such a request closes with its turn.
			closedAs(linkv1.RequestDecision_REQUEST_DECISION_ALLOW.Enum())
			return ""
		case <-s.exited:
			closed()
		case <-ctx.Done():
			closed()
		}
		break
	}
	if verdict, ok := h.lateVerdict(held); ok {
		return permissionOutput(verdict.allow, verdict.message)
	}
	return permissionDenyOutput(expired)
}

// lateVerdict returns an answer that came at the moment that the gate ended the wait.
func (h *nativeHookState) lateVerdict(held *nativeHeld) (nativeVerdict, bool) {
	select {
	case verdict := <-held.answer:
		return verdict, true
	default:
		return nativeVerdict{}, false
	}
}

// release removes a held request. It reports whether the request was still held.
func (h *nativeHookState) release(number uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, held := h.held[number]; !held {
		return false
	}
	delete(h.held, number)
	return true
}

// heldNumbers returns the numbers of the requests that wait for their answer, in ascending order.
func (h *nativeHookState) heldNumbers() []uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	numbers := make([]uint64, 0, len(h.held))
	for number := range h.held {
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	return numbers
}

// nativeAnswered says what became of an answer.
type nativeAnswered int

const (
	// nativeAnswerGiven: the waiting hook received the answer.
	nativeAnswerGiven nativeAnswered = iota
	// nativeAnswerGone: the request no longer waits.
	nativeAnswerGone
	// nativeAnswerLate: the request's turn ended or its time limit passed, so it is denied.
	nativeAnswerLate
)

// answer gives a held request its decision while its turn runs and before its time limit. An
// answer after either denies the request.
func (h *nativeHookState) answer(number uint64, verdict nativeVerdict) nativeAnswered {
	r := h.r
	r.mu.Lock()
	h.mu.Lock()
	held := h.held[number]
	if held != nil {
		select {
		case <-held.gone:
			held = nil
		case <-held.toolDone:
			held = nil
		default:
			delete(h.held, number)
		}
	}
	var current nativeGateTurn
	if h.s != nil {
		current = h.s.gateTurnLocked()
	}
	h.mu.Unlock()
	r.mu.Unlock()
	switch {
	case held == nil:
		return nativeAnswerGone
	case current != held.turn:
		held.answer <- nativeVerdict{message: nativeTurnText}
		return nativeAnswerLate
	case !time.Now().Before(held.deadline):
		held.answer <- nativeVerdict{message: held.expired}
		return nativeAnswerLate
	}
	held.answer <- verdict
	return nativeAnswerGiven
}

// admitNativeAnswer admits AnswerRequest for an interactive start. It is done once the answer
// reached the waiting hook. It fails when the request no longer waits, when its turn ended or its
// time limit passed, or when the answer is not a decision, which the program's dialog cannot take.
// Such a request is denied.
func (r *Runner) admitNativeAnswer(l *lead, request *linkv1.AnswerRequest, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetRequest() == 0 || request.GetAnswer() == nil {
		return nil, errRunnerCommand
	}
	return r.action(func(context.Context) (linkv1.CommandOutcome, error) {
		h := r.hookStateOf(l.id)
		if h == nil || l.agent != request.GetAgentId() {
			return actionFailed, nil
		}
		if !allowed(canStart) {
			// The server closes the request as not delivered. The program is denied, so that it does
			// not wait for ever.
			h.answer(request.GetRequest(), nativeVerdict{message: nativeDeniedText})
			return actionExpired, nil
		}
		decision := request.GetDecision()
		verdict := nativeVerdict{allow: decision == linkv1.RequestDecision_REQUEST_DECISION_ALLOW, message: nativeDeniedText}
		offered := verdict.allow || decision == linkv1.RequestDecision_REQUEST_DECISION_DENY
		if !offered {
			verdict.message = nativeOfferedText
		}
		if h.answer(request.GetRequest(), verdict) != nativeAnswerGiven || !offered {
			return actionFailed, nil
		}
		return actionDone, nil
	}), nil
}

// report sends one report of the hooks of a session in the session's order.
func (h *nativeHookState) report(s *nativeSession, event *linkv1.Event) error {
	if fault := h.r.opts.nativeReportFault; fault != nil {
		if err := fault(h.r.ctx, event); err != nil {
			return err
		}
	}
	return s.emitReport(event)
}

// emitReport numbers one report of the session after the start's AgentStarted and returns the
// link's error. A report that the link refuses ends the agent, as emit does.
func (s *nativeSession) emitReport(event *linkv1.Event) error {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	r, l := s.r, s.l
	select {
	case <-l.startNumber:
	case <-l.startAbort:
		return errRunnerStopping
	case <-r.ctx.Done():
		return errRunnerStopping
	}
	if _, err := r.emit(r.ctx, event); err != nil {
		if r.ctx.Err() == nil {
			s.endAgent(reasonOther)
		}
		return err
	}
	return nil
}

// nativePathKeys are the keys of a tool's path. An input that holds more than one of them names more
// than one target.
var nativePathKeys = map[string][]string{
	"Read": {"file_path", "path"}, "Edit": {"file_path", "path"}, "MultiEdit": {"file_path", "path"}, "Write": {"file_path", "path"},
	"NotebookRead": {"notebook_path"}, "NotebookEdit": {"notebook_path"},
}

// nativePermission turns a PermissionRequest hook's input into the request that the ACP runner
// describes. The kinds are those that the pinned adapter of Claude Code gives the same tools. A tool
// whose request is a question to the owner, or whose shape is unknown, is not described.
//
// A folder rule answers a request for an absolute path, which is resolved with its links followed
// in the order that the file system follows them. A relative path is resolved against the working
// folder that the hook reports with the request, with its links followed in the same order, and it
// names a file only when the result lies inside the agent's folder, which is folder, with its links
// resolved (the owner's decision of 2026-12-06). A relative path without a reported working folder,
// a relative path that leaves the agent's folder or whose resolution is uncertain, and an input that names more than one target leave the request's files unresolved, so that no folder
// rule answers it and the owner or the lead is asked.
func nativePermission(hook nativePermissionInput, folder string) (*acpPermission, bool) {
	name := hook.Tool
	if name == "" || len(name) > nativeToolNameLimit {
		return nil, false
	}
	p := &acpPermission{name: name, title: name}
	var fields map[string]json.RawMessage
	if len(hook.Input) > 0 && json.Unmarshal(hook.Input, &fields) != nil {
		return nil, false
	}
	text := func(key string, limit int) (string, bool) {
		var value string
		if json.Unmarshal(fields[key], &value) != nil {
			return "", false
		}
		n := outputPrefix([]byte(value), limit)
		return strings.ToValidUTF8(value[:n], "�"), n < len(value)
	}
	in := &p.input
	in.command, in.commandCut = text("command", requestCommandLimit)
	in.description, in.descriptionCut = text("description", requestPreviewLimit)
	// An address that was cut may name a shorter host than the one fetched, so its cut is kept.
	in.url, in.urlCut = text("url", requestURLRead)
	// A command runs in the program's folder of the moment, which the hook names.
	n := outputPrefix([]byte(hook.Cwd), requestFolderLimit)
	in.cwd, in.cwdCut = hook.Cwd[:n], n < len(hook.Cwd)
	keys, ok := nativePathKeys[name]
	if !ok {
		keys = []string{"file_path"}
	}
	var named []string
	for _, key := range keys {
		path, cut := text(key, requestPathRead)
		if cut {
			in.filesCut = true
		} else if path != "" {
			named = append(named, path)
		}
	}
	switch {
	case len(named) > 1:
		in.filesCut = true
	case len(named) == 1:
		if path, ok := nativeRequestPath(named[0], hook.Cwd, folder); ok {
			in.files = append(in.files, path)
		} else {
			in.filesCut = true
		}
	}
	switch name {
	case "AskUserQuestion":
		// A question to the owner, which the program asks in its own dialog.
		return nil, false
	case "Bash":
		p.kind = "execute"
		if in.command != "" {
			p.title = in.command
		}
	case "Read", "NotebookRead":
		p.kind = "read"
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		p.kind = "edit"
	case "WebFetch", "WebSearch":
		p.kind = "fetch"
	case "ExitPlanMode":
		p.kind = "switch_mode"
		p.text = nativePlanText
	default:
		if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
			return nativeTool(p, rest, hook.Server)
		}
		return nil, false
	}
	if len(in.files) > 0 && p.kind != "execute" && p.kind != "fetch" {
		p.title = name + " " + in.files[0]
	}
	return p, true
}

// nativeAgentFolder returns the path of the agent's folder, or nothing without one.
func nativeAgentFolder(dir *os.File) string {
	if dir == nil {
		return ""
	}
	return dir.Name()
}

// nativeRequestPath returns the absolute path of a request's target. A relative path is put after
// the reported working folder with every component kept and resolved to the place where the file
// system puts it, and it is kept only when that place lies inside the agent's folder with its links
// resolved. A working folder that the program spells through a link into the agent's folder is
// resolved before the comparison.
//
// A path without a parent component resolves through the part of it that exists, as the shared
// resolver of request paths does. In a path with a parent component, every directory before the
// last component must exist and is resolved in the order that the file system follows it, and the
// last component may name a file that does not exist yet. A missing directory before a parent
// component, a link whose target is missing and an agent's folder that cannot be resolved leave
// the path unresolved, so the request stays a card.
func nativeRequestPath(path, cwd, folder string) (string, bool) {
	if filepath.IsAbs(path) {
		return nativeAbsolutePath(path)
	}
	if !filepath.IsAbs(cwd) || strings.ContainsRune(cwd, 0) || strings.ContainsRune(path, 0) || !filepath.IsAbs(folder) {
		return "", false
	}
	joined := strings.TrimRight(cwd, string(filepath.Separator)) + string(filepath.Separator) + path
	physical, ok := nativePhysicalPath(joined)
	if !ok {
		return "", false
	}
	root, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, physical)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return physical, true
}

// nativePhysicalPath resolves an absolute path, which may hold parent components, to the place
// where the file system puts it. See nativeRequestPath.
func nativePhysicalPath(path string) (string, bool) {
	if !slices.Contains(strings.Split(path, string(filepath.Separator)), "..") {
		return resolveRequestPath("", path)
	}
	dir, last := filepath.Split(path)
	if last == "" || last == "." || last == ".." {
		resolved, err := filepath.EvalSymlinks(path)
		return resolved, err == nil
	}
	parent, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	target := filepath.Join(parent, last)
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return target, true
	} else if err != nil {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(target)
	return resolved, err == nil
}

// nativeAbsolutePath returns an absolute path for the shared resolver of request paths, which
// cleans a path before it follows links. A path with a parent component is resolved here with its
// links followed in order, as the file system resolves it, and must exist. A relative path is not
// resolved.
func nativeAbsolutePath(path string) (string, bool) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return "", false
	}
	if !slices.Contains(strings.Split(path, string(filepath.Separator)), "..") {
		return path, true
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	return resolved, true
}

// nativeTool describes a tool of a tool server, mcp__<server>__<tool>. The pinned program names
// the server in the input's mcp_server object. Its name must be the one that the tool's name
// carries, as the program writes it: other characters than letters, digits, '_' and '-' become '_'.
func nativeTool(p *acpPermission, rest string, server *nativeMCPServer) (*acpPermission, bool) {
	named, tool, found := strings.Cut(rest, "__")
	if !found || named == "" || tool == "" {
		return nil, false
	}
	if server != nil {
		if server.Name == "" || len(server.Name) > requestToolLimit || nativeToolSegment(server.Name) != named {
			return nil, false
		}
		named = server.Name
	}
	// The hook names the tool whole, or the request is not described at all, so a rule for the
	// tool answers an interactive agent as it answers any other.
	p.server, p.title, p.titleWhole, p.kind = named, tool, true, "other"
	return p, true
}

// nativeToolSegment writes a server's name as a tool's name carries it.
func nativeToolSegment(name string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			return c
		}
		return '_'
	}, name)
}

// The outputs of the hooks, in the shapes of the pinned program's documentation.

func permissionOutput(allow bool, denied string) string {
	if allow {
		return hookJSON(map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": "PermissionRequest", "decision": map[string]any{"behavior": "allow"},
		}})
	}
	return permissionDenyOutput(denied)
}

func permissionDenyOutput(message string) string {
	return hookJSON(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PermissionRequest", "decision": map[string]any{"behavior": "deny", "message": message},
	}})
}

func postToolOutput(text string) string {
	if text == "" {
		return ""
	}
	return hookJSON(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PostToolUse", "additionalContext": text,
	}})
}

func stopBlockOutput(text string) string {
	return hookJSON(map[string]any{"decision": "block", "reason": text})
}

func hookJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(data)
}

// durationText names a duration in hours, minutes and seconds.
func durationText(d time.Duration) string {
	d = d.Round(time.Second)
	var parts []string
	unit := func(n int64, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	unit(int64(d/time.Hour), "hour", "hours")
	unit(int64(d%time.Hour/time.Minute), "minute", "minutes")
	unit(int64(d%time.Minute/time.Second), "second", "seconds")
	if len(parts) == 0 {
		return "0 seconds"
	}
	return strings.Join(parts, " and ")
}
