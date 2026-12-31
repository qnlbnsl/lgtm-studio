package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The runner holds a permission request of the adapter for the owner, reports it with
// RequestAsked, and answers it when the command AnswerRequest arrives. The permissions design of
// 2026-12-01 describes it in "A request travels as an event, and its answer as a command".
const (
	// acpCancelRequestMethod is the notification by which an adapter withdraws a request.
	acpCancelRequestMethod = "$/cancel_request"
	// requestHeldLimit is the number of requests that wait for one agent at most. A request beyond
	// it is refused by the runner.
	requestHeldLimit = 16
	// requestCallLimit bounds the tool calls of a turn that the runner remembers for its requests.
	requestCallLimit = 64
)

// acpRequests holds a session's requests that wait for the owner, and what the runner needs to
// report them. Its own lock guards it. A caller that also holds acpSession.mu takes that lock
// first.
type acpRequests struct {
	mu sync.Mutex
	// level is the agent's level. A request to change the mode offers only the modes up to it.
	level linkv1.PermissionLevel
	// turn names the running turn and the emitter of its reports.
	turn requestTurn
	// next is the number of the start's last reported request. The session serves one start.
	next uint64
	held map[uint64]*heldRequest
	// An answer is still in flight after it leaves held and until the adapter receives it.
	answering int
	// A harness update waits for every open tool call in the turn.
	running map[string]bool
	// calls are the tool calls of the turn by identifier, and order is the order in which they
	// began. A request names its call, whose kind the adapter often reports only there.
	calls map[string]requestCall
	order []string
}

// requestTurn names the turn whose requests the runner reports, and the emitter that numbers its
// reports with the turn's output.
type requestTurn struct {
	agent, start, run string
	number            uint64
	emit              func(context.Context, *linkv1.Event) error
}

// requestCall is what a tool update of the turn said about one call.
type requestCall struct {
	kind, server, tool string
	// serverCut and toolCut say that the tool update cut the server's or the tool's name.
	serverCut, toolCut bool
}

// heldRequest is one request that waits for the owner.
type heldRequest struct {
	number uint64
	turn   uint64
	id     json.RawMessage
	// action is what the request asks for, which the level can refuse (levelRefuses).
	action linkv1.RequestAction
	// allow is the first option of the kind allow_once, and deny the option of the kind
	// reject_once that lets the turn continue.
	allow, deny string
	// mode says that the request changes the session's mode. Its answer is one of choices, the
	// adapter's option identifiers by choice, at the level in levels. A choice that the runner left
	// out is empty.
	mode    bool
	choices []string
	levels  []linkv1.PermissionLevel
	// planExit marks a request to leave Claude Code's plan mode.
	planExit bool
	// question is a harness's form, which the owner answers with answers (elicitation.go).
	question *heldQuestion
}

// setLevel records the agent's level, which bounds the choices of a request to change the mode.
func (q *acpRequests) setLevel(level linkv1.PermissionLevel) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.level = level
}

// currentLevel returns the level that bounds an answer now.
func (q *acpRequests) currentLevel() linkv1.PermissionLevel {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.level
}

// continueAfter makes the session number its requests after the highest number that an earlier
// session of the same start reported. A handover resumes a start in a new session.
func (q *acpRequests) continueAfter(number uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.next = max(q.next, number)
}

// beginTurn names the turn whose requests the runner reports from now on.
func (q *acpRequests) beginTurn(turn requestTurn) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.turn = turn
	q.calls, q.order, q.running = nil, nil, nil
}

// observe remembers the kind, server and tool of a decoded tool frame. Only the session's reading
// goroutine calls it.
func (q *acpRequests) observe(f *toolFrame) {
	if f.id == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	switch outputToolStatus(f.status) {
	case linkv1.ToolStatus_TOOL_STATUS_COMPLETED, linkv1.ToolStatus_TOOL_STATUS_FAILED:
		delete(q.running, f.id)
	default:
		if f.start || f.status == "pending" || f.status == "in_progress" {
			if q.running == nil {
				q.running = make(map[string]bool)
			}
			q.running[f.id] = true
		}
	}
	if f.kind == "" && f.server == "" && f.tool == "" {
		return
	}
	call, known := q.calls[f.id]
	if f.kind != "" {
		call.kind = f.kind
	}
	if f.server != "" {
		call.server, call.serverCut = f.server, f.serverCut
	}
	if f.tool != "" {
		call.tool, call.toolCut = f.tool, f.toolCut
	}
	if !known {
		if len(q.order) >= requestCallLimit {
			delete(q.calls, q.order[0])
			q.order = q.order[1:]
		}
		if q.calls == nil {
			q.calls = make(map[string]requestCall)
		}
		q.order = append(q.order, f.id)
	}
	q.calls[f.id] = call
}

// holdPermission reports a request that the owner answers and holds it until the answer. It
// returns false when the runner must answer the request itself: the turn is not active, the agent
// already waits on sixteen requests, the request offers no option of the kind allow_once, its
// shape is unknown, or no report of it could be numbered.
func (s *acpSession) holdPermission(ctx context.Context, pending *acpPending, id json.RawMessage, request *acpPermission) bool {
	q := &s.requests
	q.mu.Lock()
	level, turn, call := q.level, q.turn, q.calls[request.callID]
	full := len(q.held) >= requestHeldLimit
	q.mu.Unlock()
	if s.harness == openCodeHarness && level == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && classifyPermission(request, call) != linkv1.RequestAction_REQUEST_ACTION_READ {
		s.setup.localDenials.readOnly(request.callID)
		return false
	}
	if full || turn.emit == nil || request.allow == "" || !validACPRequestID(id) {
		return false
	}
	asked, held := s.describePermission(request, call, level)
	if asked == nil {
		return false
	}
	held.id, held.turn = bytes.Clone(id), turn.number
	// The request names the thread item of its tool call, which the turn's sender numbered
	// before.
	var item *string
	if pending != nil && pending.output != nil {
		item = pending.output.sink.toolItem(request.callID)
	}

	s.mu.Lock()
	active := pending != nil && pending.turn != nil && s.pending == pending && pending.proved &&
		!pending.cancelled && request.session == s.id
	if active {
		q.mu.Lock()
		if q.turn.number != turn.number || len(q.held) >= requestHeldLimit {
			active = false
		} else {
			q.next++
			held.number = q.next
			if q.held == nil {
				q.held = make(map[uint64]*heldRequest)
			}
			q.held[held.number] = held
		}
		q.mu.Unlock()
	}
	s.mu.Unlock()
	if !active {
		return false
	}

	report := &linkv1.RequestAsked{
		AgentId: turn.agent, StartId: turn.start, RunId: turn.run, Turn: turn.number, Request: held.number,
		ItemId: item, Body: &linkv1.RequestAsked_Permission{Permission: asked},
	}
	fitRequestAsked(report)
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RequestAsked{RequestAsked: report}}
	if turn.emit(ctx, event) != nil {
		// The owner cannot see the request, so the runner refuses it, unless the end of its turn
		// answered it already.
		return !q.release(held.number)
	}
	return true
}

// heldNumbers returns the numbers of the requests that wait for the owner, in ascending order. The
// runner holds at most requestHeldLimit of them.
func (q *acpRequests) heldNumbers() []uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.held) == 0 {
		return nil
	}
	numbers := make([]uint64, 0, len(q.held))
	for number := range q.held {
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	return numbers
}

// release removes a held request. It reports whether the request was still held.
func (q *acpRequests) release(number uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, held := q.held[number]; !held {
		return false
	}
	delete(q.held, number)
	return true
}

// answerRequest writes the answer to a held request to the adapter. It reports false when the
// request no longer waits, or when the request does not offer the answer. Such a request is
// denied, so that it no longer waits either.
//
// Every answer that allows something is bounded by the level that the holder of the writer reads,
// here and in answerPermission. A lowering sets the level
// before it writes the new mode (setLevel), so an answer that is written after the new mode always
// sees the lowered level, and an answer that saw the higher level is written before the new mode.
func (s *acpSession) answerRequest(ctx context.Context, answer *linkv1.AnswerRequest) (bool, error) {
	q := &s.requests
	q.mu.Lock()
	held := q.held[answer.GetRequest()]
	if held != nil {
		delete(q.held, held.number)
		q.answering++
	}
	q.mu.Unlock()
	if held == nil {
		return false, nil
	}
	defer func() {
		q.mu.Lock()
		q.answering--
		q.mu.Unlock()
	}()
	if held.question != nil {
		return s.answerQuestion(ctx, held, answer)
	}
	offered := false
	err := s.withWriter(ctx, func() error {
		level := q.currentLevel()
		var option string
		option, offered = held.option(answer, level)
		if offered && option == held.allow && s.levelRefuses(held.action, level) {
			option, offered = "", false
		}
		if !offered {
			option = held.deny
		}
		if held.planExit && (!offered || level == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY) {
			// The runner refuses this answer, or the level was lowered while the request waited and
			// even the owner's own rejection only follows it. Neither ends the turn (refusalOption).
			option = ""
		}
		outcome := map[string]string{"outcome": "cancelled"}
		if option != "" {
			outcome = map[string]string{"outcome": "selected", "optionId": option}
		}
		return s.write(ctx, map[string]any{
			"jsonrpc": "2.0", "id": held.id, "result": map[string]any{"outcome": outcome},
		})
	})
	return offered && err == nil, err
}

// refusalOption returns the option of a refusal that the runner decides by itself, or "" for the
// outcome cancelled. Codex needs decline to continue. If it offers only cancel, both that
// option and cancelled end the turn. The option reject of a request to leave
// Claude Code's plan mode would, because the pinned adapter 0.119.2 stops the turn at "No, keep
// planning". The outcome cancelled refuses the call alone, so the agent stays in the plan mode and
// gives its answer as text. A session that was lowered to Read only still has the tool
// (claudePlanTools).
func (s *acpSession) refusalOption(p *acpPermission) string {
	if s.setup.globalChat || planExit(p) {
		return ""
	}
	return p.option
}

// option returns the adapter's option that an answer selects. The runner never selects an option
// of the kind allow_always or reject_always for a decision: allow and deny select the options
// that the request held.
func (h *heldRequest) option(answer *linkv1.AnswerRequest, level linkv1.PermissionLevel) (string, bool) {
	switch a := answer.GetAnswer().(type) {
	case *linkv1.AnswerRequest_Decision:
		switch a.Decision {
		case linkv1.RequestDecision_REQUEST_DECISION_ALLOW:
			return h.allow, !h.mode && h.allow != ""
		case linkv1.RequestDecision_REQUEST_DECISION_DENY:
			return h.deny, true
		}
	case *linkv1.AnswerRequest_Choice:
		// A level lowered since the request was reported bounds the choice as well.
		c := int(a.Choice)
		if h.mode && c < len(h.choices) && h.choices[c] != "" && h.levels[c] <= level {
			return h.choices[c], true
		}
	}
	return "", false
}

// cancelRequests answers every request held for the turn, or for an earlier turn, with the outcome
// cancelled, as ACP asks of a runner once a turn ends or is cancelled. The server closes these
// requests itself when it applies the end of the turn.
func (s *acpSession) cancelRequests(ctx context.Context, turn uint64) error {
	q := &s.requests
	q.mu.Lock()
	var ended []*heldRequest
	for number, held := range q.held {
		if held.turn <= turn {
			ended = append(ended, held)
			delete(q.held, number)
		}
	}
	q.mu.Unlock()
	slices.SortFunc(ended, func(a, b *heldRequest) int { return compareNumbers(a.number, b.number) })
	var first error
	for _, held := range ended {
		if err := s.writeHeldCancel(ctx, held); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func compareNumbers(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// readWithdrawal reads the notification $/cancel_request, by which the adapter withdraws one of
// its requests. A held request is answered with the outcome cancelled, as ACP asks, and closes
// with RequestClosed. A withdrawal of any other request changes nothing.
func (s *acpSession) readWithdrawal(ctx context.Context, reader *bufio.Reader) error {
	d := acpDecoder{ctx: ctx, reader: reader, sink: &s.controlCredit, skipRecording: true}
	var version string
	var requestID json.RawMessage
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "jsonrpc":
			return true, d.discriminator(&version, 3)
		case "params":
			return true, acpReadFields(&d, 1, func(key string) (bool, error) {
				if key != "requestId" {
					return false, nil
				}
				return true, acpReadScalar(&d, 2, func(raw []byte) error {
					requestID = bytes.Clone(raw)
					return nil
				})
			})
		}
		return false, nil
	})
	if err != nil || version != "2.0" {
		return errACPFrame
	}
	if next, err := d.space(); err != nil || next != '\n' {
		return errACPFrame
	}
	if err := d.expect('\n'); err != nil {
		return errACPFrame
	}
	if len(requestID) == 0 {
		return nil
	}

	q := &s.requests
	q.mu.Lock()
	var withdrawn *heldRequest
	for number, held := range q.held {
		if bytes.Equal(held.id, requestID) {
			withdrawn = held
			delete(q.held, number)
			break
		}
	}
	turn := q.turn
	q.mu.Unlock()
	if withdrawn == nil {
		return nil
	}
	if err := s.readerWrite(ctx, func() any { return heldCancelFrame(withdrawn) }); err != nil {
		return err
	}
	if turn.emit != nil {
		// The start's identity is the same in every turn of the session.
		_ = turn.emit(ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RequestClosed{
			RequestClosed: &linkv1.RequestClosed{AgentId: turn.agent, StartId: turn.start, RunId: turn.run, Request: withdrawn.number},
		}})
	}
	return nil
}

// admitAnswer admits the command AnswerRequest. It is done once the runner wrote the answer to the
// adapter, and it fails when the request no longer waits or does not offer the answer.
func (r *Runner) admitAnswer(request *linkv1.AnswerRequest, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetRequest() == 0 || request.GetAnswer() == nil {
		return nil, errRunnerCommand
	}
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		r.mu.Lock()
		expired := !allowed(canStart)
		var session *acpSession
		if l := r.leads[request.GetStartId()]; l != nil && l.agent == request.GetAgentId() && l.endReason == 0 {
			session = l.session
		}
		r.mu.Unlock()
		if expired {
			// The server closes the request as not delivered, and refuses every later answer. The
			// request is denied, so that the adapter does not wait for ever.
			if session != nil {
				_, _ = session.answerRequest(ctx, deniedAnswer(request))
			}
			return actionExpired, nil
		}
		if session == nil {
			return actionFailed, nil
		}
		if answered, _ := session.answerRequest(ctx, request); !answered {
			return actionFailed, nil
		}
		return actionDone, nil
	}), nil
}

// deniedAnswer is the answer that the runner gives a request whose AnswerRequest expired: a denial
// once. A request to change the mode then keeps the mode, and a harness's form is declined.
func deniedAnswer(request *linkv1.AnswerRequest) *linkv1.AnswerRequest {
	return &linkv1.AnswerRequest{
		AgentId: request.GetAgentId(), StartId: request.GetStartId(), Request: request.GetRequest(),
		Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_DENY},
	}
}
