package runner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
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
// Each hook of the program runs the client's own program by its full path, `lgtm-client hook <kind>
// <socket> <token>` (rule 25). The hook program reads the hook's input, sends it to the keeper over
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

// HookRole is the client's role that a hook of an interactive start runs.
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
	nativeExpiredStart = "No answer reached this request within its time limit of "
)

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
	return shellQuote(c.Program) + " " + HookRole + " " + kind + " " + shellQuote(c.Socket) + " " + c.Token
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
}

// nativeHookState is the hook channel of one interactive start: its session once attached, its held
// permission requests and its inbox of messages.
type nativeHookState struct {
	r   *Runner
	l   *lead
	key toolKey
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
	// inbox holds the messages that wait for a hook of the running turn (native_inbox.go).
	inbox []*nativeMessage
}

// nativeHeld is one permission request that waits for its answer.
type nativeHeld struct {
	number uint64
	// answer receives true for allow and false for deny, once.
	answer chan bool
}

// hookProgram returns the client program that the hooks run.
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

// bindNativeHooks gives an interactive start its hook channel: the runner's socket, opened at the
// first such start, and a token of the start. The plan's hooks run the client program with both,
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
	state := &nativeHookState{
		r: r, l: l, key: keyOfSecret(token), attached: make(chan struct{}),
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
	plan.hook = nativeHookCommand{Program: program, Socket: socket, Token: token}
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
		request.answer <- false
	}
	for _, m := range inbox {
		m.place(false)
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
	// A socket of an earlier run of this client is stale: the state folder has one client.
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
	// The hook program sends nothing after its input. Its end, for example when the program
	// cancels a hook, ends the read.
	gone := make(chan struct{})
	go func() {
		_, _ = reader.ReadByte()
		close(gone)
	}()
	writeHookReply(conn, nativeHookReply{Output: state.apply(ctx, s, request.Input, gone)})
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

func writeHookReply(conn net.Conn, reply nativeHookReply) {
	data, err := json.Marshal(reply)
	if err != nil {
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(nativeHookReadLimit))
	_, _ = conn.Write(append(data, '\n'))
}

// apply applies one hook of the program and returns the text that the hook prints. The hook's own
// event name decides, and the kind of its command only shapes the hook program's own failure.
func (h *nativeHookState) apply(ctx context.Context, s *nativeSession, input json.RawMessage, gone <-chan struct{}) string {
	var head struct {
		Event string `json:"hook_event_name"`
	}
	_ = json.Unmarshal(input, &head)
	switch head.Event {
	case "PermissionRequest":
		return h.gate(ctx, s, input, gone)
	case "PostToolUse":
		return postToolOutput(h.take(ctx, s))
	case "Stop":
		// What waits is handed over, and the turn continues. The turn ends at the next Stop.
		if text := h.take(ctx, s); text != "" {
			return stopBlockOutput(text)
		}
	}
	if signal, ok := s.adapter.signal(input); ok {
		// The hook returns once its signal has its place in the order of the transcript. The end
		// of a turn is reported when the transcript has settled (flushTranscriptEnd).
		s.observeHook(input, signal)
	}
	return ""
}

// nativePermissionInput is what the gate reads of a PermissionRequest hook's input.
type nativePermissionInput struct {
	Tool   string          `json:"tool_name"`
	Input  json.RawMessage `json:"tool_input"`
	Server string          `json:"mcp_server"`
	Cwd    string          `json:"cwd"`
}

// gate holds a permission request of the program for the owner, as the ACP runner does, and
// returns the answer as the hook's decision. A request that the gate cannot describe, or that comes
// while no turn is open in the program, gets no decision, so the program shows its own dialog.
func (h *nativeHookState) gate(ctx context.Context, s *nativeSession, input json.RawMessage, gone <-chan struct{}) string {
	r, l := h.r, h.l
	var hook nativePermissionInput
	if json.Unmarshal(input, &hook) != nil {
		return ""
	}
	permission, ok := nativePermission(hook)
	if !ok {
		return ""
	}
	// A turn that the owner typed is a turn of the gate too (rule 15). The server numbers it, so
	// the request names it by the identifier of its transcript reports.
	r.mu.Lock()
	var turn uint64
	var terminalTurn *string
	if t := s.turn; t != nil && t.submitted && !t.cancelled {
		turn = t.t.number
		if id := t.transcript.terminalID; t.owned() && id != "" {
			terminalTurn = proto.String(id)
		}
	}
	r.mu.Unlock()
	if turn == 0 && terminalTurn == nil {
		return ""
	}
	described := &acpSession{harness: claudeHarness, filter: r.opts.Filter, dir: l.checkout.Dir}
	asked, _ := described.describePermission(permission, requestCall{}, linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED)
	if asked == nil {
		return ""
	}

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
	held := &nativeHeld{number: h.next, answer: make(chan bool, 1)}
	if h.held == nil {
		h.held = make(map[uint64]*nativeHeld)
	}
	h.held[held.number] = held
	h.mu.Unlock()

	report := &linkv1.RequestAsked{
		AgentId: l.agent, StartId: l.id, RunId: l.run, Turn: turn, TerminalTurnId: terminalTurn, Request: held.number,
		Body: &linkv1.RequestAsked_Permission{Permission: asked},
	}
	fitRequestAsked(report)
	if err := s.emitReport(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RequestAsked{RequestAsked: report}}); err != nil {
		if h.release(held.number) {
			return permissionDenyOutput(nativeUnseenText)
		}
		return permissionOutput(<-held.answer, nativeDeniedText)
	}

	limit := r.opts.nativeGateLimit
	if limit <= 0 {
		limit = nativeGateTimeout - nativeGateMargin
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	closed := func() {
		if h.release(held.number) {
			_ = s.emitReport(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RequestClosed{
				RequestClosed: &linkv1.RequestClosed{AgentId: l.agent, StartId: l.id, RunId: l.run, Request: held.number},
			}})
		}
	}
	select {
	case allow := <-held.answer:
		return permissionOutput(allow, nativeDeniedText)
	case <-timer.C:
		closed()
	case <-gone:
		// The program ended the hook: it was interrupted, or it closed. Nobody reads an answer.
		closed()
		return ""
	case <-s.exited:
		closed()
	case <-ctx.Done():
		closed()
	}
	// An answer that came at the same moment wins.
	select {
	case allow := <-held.answer:
		return permissionOutput(allow, nativeDeniedText)
	default:
	}
	return permissionDenyOutput(nativeExpiredStart + durationText(limit) + ", so it is denied.")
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

// answer gives a held request its answer. It reports false when the request no longer waits.
func (h *nativeHookState) answer(number uint64, allow bool) bool {
	h.mu.Lock()
	held := h.held[number]
	delete(h.held, number)
	h.mu.Unlock()
	if held == nil {
		return false
	}
	held.answer <- allow
	return true
}

// admitNativeAnswer admits AnswerRequest for an interactive start. It is done once the answer
// reached the waiting hook, and it fails when the request no longer waits or when the answer is not
// a decision, which the program's dialog cannot take. Such a request is denied.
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
			h.answer(request.GetRequest(), false)
			return actionExpired, nil
		}
		decision := request.GetDecision()
		offered := decision == linkv1.RequestDecision_REQUEST_DECISION_ALLOW || decision == linkv1.RequestDecision_REQUEST_DECISION_DENY
		if !h.answer(request.GetRequest(), offered && decision == linkv1.RequestDecision_REQUEST_DECISION_ALLOW) || !offered {
			return actionFailed, nil
		}
		return actionDone, nil
	}), nil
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

// nativePermission turns a PermissionRequest hook's input into the request that the ACP runner
// describes. The kinds are those that the pinned adapter of Claude Code gives the same tools. A tool
// whose request is a question to the owner, or whose shape is unknown, is not described.
func nativePermission(hook nativePermissionInput) (*acpPermission, bool) {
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
	in.url, _ = text("url", requestURLRead)
	in.plan, in.planCut = text("plan", requestPreviewLimit)
	// A command runs in the program's folder of the moment, which the hook names.
	n := outputPrefix([]byte(hook.Cwd), requestFolderLimit)
	in.cwd, in.cwdCut = hook.Cwd[:n], n < len(hook.Cwd)
	for _, key := range []string{"file_path", "notebook_path", "path"} {
		if path, cut := text(key, requestPathRead); cut {
			in.filesCut = true
		} else if path != "" {
			in.files = append(in.files, path)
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
	case "Glob", "Grep", "LS":
		p.kind = "search"
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		p.kind = "edit"
	case "WebFetch", "WebSearch":
		p.kind = "fetch"
	case "ExitPlanMode":
		p.kind = "switch_mode"
	default:
		if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
			server, tool, found := strings.Cut(rest, "__")
			if hook.Server != "" {
				server = hook.Server
			}
			if !found || server == "" || tool == "" {
				return nil, false
			}
			p.server, p.title = server, tool
			p.kind = "other"
			return p, true
		}
		p.kind = "other"
	}
	if len(in.files) > 0 && p.kind != "execute" && p.kind != "fetch" {
		p.title = name + " " + in.files[0]
	}
	return p, true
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
