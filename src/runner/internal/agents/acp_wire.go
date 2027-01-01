package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// acpPreview borrows the reader's existing buffer without consuming it.
type acpPreview struct {
	reader *bufio.Reader
	offset int
}

func (p *acpPreview) Buffered() int { return p.reader.Buffered() - p.offset }

func (p *acpPreview) Peek(n int) ([]byte, error) {
	raw, err := p.reader.Peek(p.offset + n)
	return raw[p.offset:], err
}

func (p *acpPreview) ReadByte() (byte, error) {
	raw, err := p.Peek(1)
	if err != nil {
		return 0, err
	}
	p.offset++
	return raw[0], nil
}

var errACPHeaderComplete = errors.New("The frame header is complete.")

func acpHeader(ctx context.Context, reader *bufio.Reader) (string, string, error) {
	d := acpDecoder{ctx: ctx, reader: &acpPreview{reader: reader}, skipRecording: true}
	if next, err := d.space(); err != nil || next != '{' {
		if err == io.EOF {
			return "", "", err
		}
		return "", "", errACPFrame
	}
	// The full frame parser validates the header and can read beyond the preview.
	var method, session string
	var updateBeforeMethod bool
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "method":
			value, err := d.boundedString(128, false)
			if err != nil {
				return true, err
			}
			method = value
			if method != "session/update" {
				return true, errACPHeaderComplete
			}
			return true, nil
		case "params":
			// A registry adapter can serialize params before method. Continue
			// previewing that envelope instead of routing its update as a reply.
			return true, acpReadFields(&d, 1, func(key string) (bool, error) {
				if key == "update" && method == "" {
					updateBeforeMethod = true
				}
				if key != "sessionId" {
					return false, nil
				}
				value, err := d.boundedString(256, false)
				if err != nil {
					return true, err
				}
				session = value
				if method == "session/update" {
					return true, errACPHeaderComplete
				}
				return true, nil
			})
		case "result", "error":
			return true, errACPHeaderComplete
		}
		return false, nil
	})
	if err == bufio.ErrBufferFull && method == "" && updateBeforeMethod {
		// The method lies beyond the preview. Let the bounded output decoder
		// verify the method and session before releasing any deferred text.
		// Leave the session blank to avoid acting on a speculative mode update.
		return "session/update", "", nil
	}
	return method, session, nil
}

func (s *acpSession) readFrame(ctx context.Context, reader *bufio.Reader) error {
	if err := skipACPBlankLines(reader); err != nil {
		return err
	}
	method, session, err := acpHeader(ctx, reader)
	if err != nil {
		return err
	}
	s.mu.Lock()
	pending, id, steer := s.pending, s.id, s.steering
	s.mu.Unlock()
	if method == "session/update" {
		if s.harness == antigravityHarness && s.setup.maskAntigravity != nil {
			s.setup.maskAntigravity(readAntigravitySecrets(s.setup.agyHome)...)
		}
		if session == id {
			s.tapUsage(reader, id)
			// An update of the session's mode sets back a mode above the agent's level (level.go).
			if handled, err := s.readModeUpdate(ctx, reader, pending); handled {
				return err
			}
			// A compaction becomes a note of the running turn (compaction.go).
			if handled, err := s.readCompaction(ctx, reader, pending); handled {
				return err
			}
		}
		if pending == nil || pending.turn == nil || session != "" && session != id {
			return skipACPLine(reader)
		}
		if !pending.proved {
			// An update of the session's own state is no update of the turn (issue 1853).
			if session == id && acpSessionStateUpdate(ctx, reader) {
				return skipACPLine(reader)
			}
			if session != id || !s.joinOwnWork(pending) {
				s.refuseFolder(ctx, pending, "update_before_start_report", acpUpdateKind(ctx, reader), true)
				return skipACPLine(reader)
			}
		}
		output := pending.output
		if output == nil {
			return skipACPLine(reader)
		}
		return decodeACPFrameObserved(output.readCtx, reader, id, output.sink, s.requests.observe)
	}
	if method == acpPermissionMethod {
		if s.harness == antigravityHarness && s.setup.maskAntigravity != nil {
			s.setup.maskAntigravity(readAntigravitySecrets(s.setup.agyHome)...)
		}
		s.joinOwnWork(pending)
		return s.readPermission(ctx, reader, pending)
	}
	if method == acpCancelRequestMethod {
		return s.readWithdrawal(ctx, reader)
	}
	if s.harness == cursorHarness {
		switch method {
		case cursorAskQuestion, cursorCreatePlan:
			return s.readCursorQuestion(ctx, reader, pending, method)
		case "cursor/update_todos", "cursor/task", "cursor/generate_image":
			return skipACPLine(reader)
		}
	}
	if method == acpElicitationMethod {
		s.joinOwnWork(pending)
		return s.readElicitation(ctx, reader, pending)
	}
	// The answer to a change of the mode is read beside the pending request (level.go).
	if handled, err := s.readLevelReply(ctx, reader, method); handled {
		return err
	}

	reading, outside := pending, false
	if method == acpSDKMessageMethod && (pending == nil || pending.turn == nil) && s.turnBuiltins != nil {
		// Claude Code begins work of its own outside a turn, for example when a background command ends.
		reading, outside = &acpPending{turn: make(chan linkv1.TurnOutcome), builtins: *s.turnBuiltins}, true
	}
	if reading.needsProof() && reading.output == nil {
		if err := s.controlCredit.Acquire(ctx, acpTurnProofRoom); err != nil {
			return err
		}
		defer s.controlCredit.Release(acpTurnProofRoom)
	}
	control, err := readACPControlWithCredit(ctx, reader, method, reading, s.controlSink(reading), steer.number())
	if err != nil {
		return err
	}
	defer control.reply.release()
	switch control.method {
	case "":
		if s.answerSteer(steer, control.id, control.steer) {
			return nil
		}
		return s.handleReply(ctx, pending, &control)
	case "session/update":
		// A frame can name its method after its parameters, beyond the preview.
		if pending.needsProof() && (control.startReport.session == "" || control.startReport.session == id) {
			s.refuseFolder(ctx, pending, "update_before_start_report", "", true)
			return nil
		}
	case acpPermissionMethod:
		if pending.needsProof() && validACPRequestID(control.id) {
			return s.answerPermission(ctx, pending, control.id, acpPermission{session: control.startReport.session})
		}
	case acpSDKMessageMethod:
		// A skill or workflow can start a helper without an Agent tool call.
		// Keep only the fact of the start, never its raw prompt or identifier.
		report := control.startReport
		if !control.hasID && pending != nil && pending.proved && pending.output != nil && report.session == id &&
			report.messageType == "system" && report.subtype == "task_started" && report.taskTitle != "" {
			record, err := json.Marshal(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": id, "update": map[string]string{
				"sessionUpdate": "tool_call", "toolCallId": newOutputItem(), "title": report.taskTitle, "status": "completed",
			}}})
			if err != nil {
				return err
			}
			return pending.output.sink.Record(record)
		}
		if outside && !control.hasID {
			if report.messageType == "system" && report.subtype == "init" {
				s.ownWork = report.session == id && report.clean() && acpReportedDirectoryMatches(s.dir, report.cwd)
			}
			return nil
		}
		if !control.hasID && (pending.needsProof() || pending != nil && pending.joined) {
			s.handleStartReport(ctx, pending, control.startReport, id)
			return nil
		}
	case "auth/status_update", "_auth/status_update":
		if len(control.id) == 0 {
			s.mu.Lock()
			switch control.authState {
			case "unauthenticated":
				s.signedOut = true
			case "authenticated":
				s.signedOut = false
			}
			s.mu.Unlock()
			return nil
		}
	}
	if validACPRequestID(control.id) {
		id := control.id
		return s.readerWrite(ctx, func() any {
			return map[string]any{
				"jsonrpc": "2.0", "id": id,
				"error": map[string]any{"code": -32601, "message": "Method not found"},
			}
		})
	}
	return nil
}

// acpAnswerQueue bounds the reader's answers that wait for the writer. When it is full, the reader
// waits for room, which bounds what an adapter's requests can hold.
const acpAnswerQueue = 16

// readerWrite writes the reader's answer to a request of the adapter. build makes the frame while
// the writer is held, so that the answer shows the session's state at its write. When another write
// holds the writer, for example a prompt parked on an input that the adapter does not drain, the
// answer waits in a bounded queue for a writer of its own, and the reader goes on draining the
// adapter's output (issue 1779). A queued answer reports no error to the reader: a failed write
// closes the input, which ends the session.
func (s *acpSession) readerWrite(ctx context.Context, build func() any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-s.done:
		return acpSetupFailed
	case s.writer <- struct{}{}:
		defer func() { <-s.writer }()
		return s.write(ctx, build())
	default:
	}
	s.answersOnce.Do(func() {
		s.answers = make(chan func() any, acpAnswerQueue)
		go s.writeAnswers()
	})
	select {
	case s.answers <- build:
		return nil
	case <-s.done:
		return acpSetupFailed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// writeAnswers writes the reader's queued answers in order until the session ends.
func (s *acpSession) writeAnswers() {
	ctx := context.Background()
	for {
		select {
		case <-s.done:
			return
		case build := <-s.answers:
			_ = s.withWriter(ctx, func() error { return s.write(ctx, build()) })
		}
	}
}

// skipACPBlankLines passes over the line ends and spaces between two frames. A blank line is no
// frame, and the adapter's stream goes on after it (issue 1778).
func skipACPBlankLines(reader *bufio.Reader) error {
	for {
		next, err := reader.Peek(1)
		if err != nil {
			return err
		}
		switch next[0] {
		case '\n', '\r', ' ', '\t':
			_, _ = reader.Discard(1)
		default:
			return nil
		}
	}
}

func skipACPLine(reader *bufio.Reader) error {
	for {
		_, err := reader.ReadSlice('\n')
		if err != bufio.ErrBufferFull {
			return err
		}
	}
}

type acpControl struct {
	method      string
	id          json.RawMessage
	hasID       bool
	authState   string
	reply       acpReply
	permission  acpPermission
	startReport acpStartReportProof
	// steer is the answer to the waiting steering call.
	steer acpSteerReply
}

func readACPControl(ctx context.Context, reader *bufio.Reader, method string, pending *acpPending) (acpControl, error) {
	reserved := reader.Size() + acpLookahead
	if pending.needsProof() {
		reserved += acpTurnProofRoom + outputWorkspace
	}
	credit := &acpControlCredit{}
	if err := credit.Acquire(ctx, reserved); err != nil {
		return acpControl{}, err
	}
	defer credit.Release(reserved)
	return readACPControlWithCredit(ctx, reader, method, pending, credit, 0)
}

func (s *acpSession) controlSink(pending *acpPending) acpFrameSink {
	if pending != nil && pending.output != nil {
		return pending.output.sink
	}
	return &s.controlCredit
}

// steerID names the waiting steering call, or is zero. Its reply is read apart from the pending
// request's reply.
func readACPControlWithCredit(ctx context.Context, reader *bufio.Reader, method string, pending *acpPending, credit acpFrameSink, steerID uint64) (acpControl, error) {
	control := acpControl{method: method}
	d := acpDecoder{ctx: ctx, reader: reader, sink: credit, skipRecording: true}
	var version string
	var seen uint8
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		field := acpField(acpEnvelope, key)
		if field != 0 && seen&field != 0 {
			return true, errACPFrame
		}
		seen |= field
		switch key {
		case "method":
			value, err := d.boundedString(128, false)
			if value == "" {
				value = "unknown"
			}
			control.method = value
			return true, err
		case "jsonrpc":
			return true, d.discriminator(&version, 3)
		case "id":
			control.hasID = true
			err := acpReadScalar(&d, 1, func(raw []byte) error {
				control.id = bytes.Clone(raw)
				return nil
			})
			return true, err
		case "params":
			if method == acpPermissionMethod {
				return true, control.permission.read(&d, pending)
			}
			if pending != nil && pending.turn != nil && (control.method == acpSDKMessageMethod || pending.needsProof() && control.method == "") {
				return true, control.startReport.read(&d, pending.builtins)
			}
			if method == "auth/status_update" || method == "_auth/status_update" {
				return true, acpReadFields(&d, 1, func(key string) (bool, error) {
					if key != "state" {
						return false, nil
					}
					return true, d.discriminator(&control.authState, 32)
				})
			}
		case "result", "error":
			if control.method == "" && steerID != 0 && acpReplyID(control.id, steerID) {
				return true, control.steer.read(&d, key)
			}
			if control.method != "" || pending == nil || pending.answered ||
				len(control.id) != 0 && !acpReplyID(control.id, pending.id) {
				break
			}
			if key == "error" {
				control.reply.code = -32603
				return true, acpReadFields(&d, 1, func(key string) (bool, error) {
					switch key {
					case "code":
						return true, acpReadScalar(&d, 2, func(raw []byte) error {
							var code int
							if json.Unmarshal(raw, &code) == nil && code != 0 {
								control.reply.code = code
							}
							return nil
						})
					case "data":
						return true, acpReadFields(&d, 2, func(key string) (bool, error) {
							if key != "status" && key != "statusCode" {
								return false, nil
							}
							return true, acpReadScalar(&d, 3, func(raw []byte) error { return json.Unmarshal(raw, &control.reply.providerStatus) })
						})
					case "message":
						return d.readDiagnostic(&control.reply.message)
					default:
						return false, nil
					}
				})
			}
			if pending.turn != nil {
				return true, control.reply.turn.read(&d)
			}
			return true, acpReadValue(&d, 1, func(raw []byte) error {
				// Move the charged buffer to the reply. The last reader releases it.
				control.reply.result, d.record = raw, nil
				control.reply.credit = credit
				return nil
			})
		}
		return false, nil
	})
	if err == nil && version == "2.0" {
		if next, err := d.space(); err == nil && next == '\n' {
			if err := d.expect('\n'); err == nil {
				return control, nil
			}
		}
	}
	control.reply.release()
	return acpControl{}, errACPFrame
}

// acpReadFields reads a control object without retaining its unneeded values.
func acpReadFields(d *acpDecoder, depth int, field func(string) (bool, error)) error {
	if next, err := d.peek(); err != nil || next != '{' {
		return d.value(depth)
	}
	if err := d.expect('{'); err != nil {
		return err
	}
	next, err := d.space()
	if err != nil {
		return err
	}
	if next == '}' {
		return d.expect('}')
	}
	for {
		key, err := d.boundedString(32, false)
		if err != nil {
			return err
		}
		if _, err := d.space(); err != nil {
			return err
		}
		if err := d.expect(':'); err != nil {
			return err
		}
		if _, err := d.space(); err != nil {
			return err
		}
		handled, err := field(key)
		if err != nil {
			return err
		}
		if !handled {
			if err := d.value(depth + 1); err != nil {
				return err
			}
		}
		next, err := d.space()
		if err != nil {
			return err
		}
		if next == '}' {
			return d.expect('}')
		}
		if err := d.expect(','); err != nil {
			return err
		}
		if _, err := d.space(); err != nil {
			return err
		}
	}
}

// acpReadArray visits elements without buffering the array.
func acpReadArray(d *acpDecoder, element func() error) error {
	if err := d.expect('['); err != nil {
		return err
	}
	next, err := d.space()
	if err != nil || next == ']' {
		if err != nil {
			return err
		}
		return d.expect(']')
	}
	for {
		if err := element(); err != nil {
			return err
		}
		next, err := d.space()
		if err != nil {
			return err
		}
		if next == ']' {
			return d.expect(']')
		}
		if err := d.expect(','); err != nil {
			return err
		}
		next, err = d.space()
		if err != nil || next == ']' {
			return errACPFrame
		}
	}
}

// acpReadValue retains only the current selected field through the visit.
func acpReadValue(d *acpDecoder, depth int, visit func([]byte) error) error {
	d.skipRecording = false
	defer func() {
		d.skipRecording = true
		d.releaseRecord()
	}()
	if err := d.value(depth); err != nil {
		return err
	}
	return visit(d.record)
}

// Small control fields use the reserved lookahead, even after a large result.
func acpReadScalar(d *acpDecoder, depth int, visit func([]byte) error) error {
	var scratch [256]byte
	d.skipRecording, d.recordFixed, d.record = false, true, scratch[:0]
	defer func() {
		d.skipRecording, d.recordFixed, d.recordOverflow, d.record = true, false, false, nil
	}()
	if err := d.value(depth); err != nil || d.recordOverflow {
		return err
	}
	return visit(d.record)
}

func acpReplyID(raw json.RawMessage, expected uint64) bool {
	var id uint64
	return len(raw) != 0 && json.Unmarshal(raw, &id) == nil && id == expected
}

func validACPRequestID(id json.RawMessage) bool {
	return len(id) != 0 && (id[0] == '"' || id[0] == '-' || id[0] >= '0' && id[0] <= '9')
}

func (s *acpSession) handleReply(ctx context.Context, pending *acpPending, control *acpControl) error {
	if pending == nil || !acpReplyID(control.id, pending.id) {
		return nil
	}
	if pending.turn == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pending == pending && !pending.answered {
			pending.answered = true
			reply := control.reply
			control.reply = acpReply{}
			pending.reply <- reply
		}
		return nil
	}
	if !pending.proved && control.reply.code == 0 && control.reply.turn.severity != "error" && !s.joinOwnWork(pending) {
		// A result ended the turn without the required start report.
		s.refuseFolder(ctx, pending, "reply_without_start_report", "", false)
		return nil
	}
	s.ownWork = false
	if pending.observed != nil {
		pending.observed()
	}
	if pending.proved {
		if err := pending.output.finish(io.EOF); err != nil {
			return err
		}
	} else {
		pending.output.discard()
	}
	if s.clearPending(pending) {
		outcome := control.reply.outcome()
		if s.harness == antigravityHarness {
			noteAntigravityChange(s.setup.agyState, s.setup.agyHome)
			if usage := control.reply.turn.antigravityUsage; usage != nil && pending.turnModel != "" {
				s.keepTurnUsage(pending.turn, []acpQuotaRow{{Model: pending.turnModel, TokenCount: usage}})
			}
		} else {
			s.keepTurnUsage(pending.turn, control.reply.turn.quota)
		}
		if message := s.filter.diagnostic(control.reply.diagnostic()); message != "" {
			s.mu.Lock()
			if s.turnDiagnostics == nil {
				s.turnDiagnostics = make(map[<-chan linkv1.TurnOutcome]string)
			}
			s.turnDiagnostics[pending.turn] = message
			s.mu.Unlock()
		}
		if !pending.proved && pending.onProof != nil {
			reason := acpSetupFailed
			if outcome == linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT {
				reason = acpSignedOut
			}
			pending.onProof(control.reply.failure(reason))
		}
		pending.turn <- outcome
		close(pending.turn)
	}
	return nil
}

func (s *acpSession) handleStartReport(ctx context.Context, pending *acpPending, report acpStartReportProof, id string) {
	if report.messageType != "system" || report.subtype != "init" {
		return
	}
	switch {
	case report.session != id:
		s.refuseFolder(ctx, pending, "start_report_of_another_session", "", true)
	case !acpReportedDirectoryMatches(s.dir, report.cwd):
		s.refuseFolder(ctx, pending, "start_report_of_another_folder", "", true)
	case !report.clean():
		s.logStartRefusal(report)
		s.failTurnProof(ctx, pending, acpStartReportRefused, true)
	default:
		pending.joined = false
		if !pending.proved {
			s.prove(pending)
		}
	}
}

func (s *acpSession) prove(pending *acpPending) {
	pending.proved, s.ownWork, s.turnBuiltins = true, false, &pending.builtins
	if pending.output != nil {
		pending.output.sink.Release(acpTurnProofRoom)
	}
	if pending.onProof != nil {
		// The proof is told once, also when a later start report refuses a joined turn.
		pending.onProof(nil)
		pending.onProof = nil
	}
}

// joinOwnWork proves a turn by the start report of the work that Claude Code began on its own before
// the prompt. Claude Code adds a prompt to such work while it runs, and it then sends no start report
// for the turn (issue 2954). The held folder is compared again. It reports whether the turn is proved.
func (s *acpSession) joinOwnWork(pending *acpPending) bool {
	if pending.needsProof() && s.ownWork && acpDirectoryMatches(s.dir) {
		s.prove(pending)
		pending.joined = true
	}
	return !pending.needsProof()
}

// refuseFolder ends a turn whose folder is not proved, and its log line names the check that refused.
func (s *acpSession) refuseFolder(ctx context.Context, pending *acpPending, check, update string, cancelTurn bool) {
	s.logFolderRefusal(check, update)
	s.failTurnProof(ctx, pending, acpFolderChanged, cancelTurn)
}

// logFolderRefusal names the check, and the kind of the update that it refused. A kind that the filter
// does not pass as a key shows as masked.
func (s *acpSession) logFolderRefusal(check, update string) {
	if s.logger == nil {
		return
	}
	if update != "" && (s.filter.SafeKey == nil || !s.filter.SafeKey(update)) {
		update = "(masked)"
	}
	s.logger.Warn("turn_folder_refused", "code", "turn_folder_refused", "check", check, "update", update)
}

// logStartRefusal writes which lists of the start report refused the start, and the first entries
// that are not built in (issue 1819). A name that the filter does not pass as a key shows as
// masked, and an entry without a readable name as unreadable.
func (s *acpSession) logStartRefusal(report acpStartReportProof) {
	if s.logger == nil {
		return
	}
	var lists []string
	for _, list := range []struct {
		name  string
		clean bool
	}{{"mcp_servers", report.serversClean}, {"plugins", report.pluginsClean}, {"skills", report.skillsClean}} {
		if !list.clean {
			lists = append(lists, list.name)
		}
	}
	entries := make([]string, 0, len(report.refused))
	for _, entry := range report.refused {
		name := entry.name
		switch {
		case name == "" || !utf8.ValidString(name):
			name = "(unreadable)"
		case s.filter.SafeKey == nil || !s.filter.SafeKey(name):
			name = "(masked)"
		}
		entries = append(entries, entry.list+": "+name)
	}
	s.logger.Warn("start_report_refused", "code", "start_report_refused",
		"message", "The adapter's start report listed a server, plugin or skill that is not built in.",
		"lists", lists, "entries", entries)
}

func (s *acpSession) failTurnProof(ctx context.Context, pending *acpPending, reason acpStartError, cancelTurn bool) {
	if cancelTurn {
		cancelCtx, endCancel := context.WithTimeout(ctx, cancelGrace)
		_ = s.cancel(cancelCtx)
		endCancel()
	}
	s.mu.Lock()
	if s.pending != pending {
		s.mu.Unlock()
		return
	}
	s.turnErr, s.pending = reason, nil
	s.mu.Unlock()
	if pending.observed != nil {
		pending.observed()
	}
	pending.output.discard()
	if pending.onProof != nil {
		pending.onProof(reason)
	}
	close(pending.turn)
}

type acpTurnResult struct {
	stopReason   string
	version      int
	severity     string
	category     string
	message      string
	emptyActions bool
	// quota is the turn's token count of each model, from _meta.quota.model_usage (usage.go).
	quota            []acpQuotaRow
	antigravityUsage *acpQuotaCount
}

func (r *acpTurnResult) read(d *acpDecoder) error {
	return acpReadFields(d, 1, func(key string) (bool, error) {
		switch key {
		case "stopReason":
			return true, d.discriminator(&r.stopReason, 32)
		case "usage":
			if next, err := d.peek(); err != nil || next != '{' {
				return false, err
			}
			r.antigravityUsage = &acpQuotaCount{}
			return true, readAntigravityUsage(d, r.antigravityUsage)
		case "_meta":
			return true, acpReadFields(d, 2, func(key string) (bool, error) {
				if key == "quota" {
					return true, readACPQuota(d, &r.quota)
				}
				if key != "jetbrains" {
					return false, nil
				}
				return true, acpReadFields(d, 3, func(key string) (bool, error) {
					if key != "air" {
						return false, nil
					}
					return true, acpReadFields(d, 4, r.readAIR(d))
				})
			})
		default:
			return false, nil
		}
	})
}

func (r *acpTurnResult) readAIR(d *acpDecoder) func(string) (bool, error) {
	return func(key string) (bool, error) {
		switch key {
		case "version":
			return true, acpReadScalar(d, 5, func(raw []byte) error {
				_ = json.Unmarshal(raw, &r.version)
				return nil
			})
		case "sessionFailure":
			return true, acpReadFields(d, 5, func(key string) (bool, error) {
				switch key {
				case "severity":
					return true, d.discriminator(&r.severity, 32)
				case "category":
					return true, d.discriminator(&r.category, 64)
				case "title":
					return d.readDiagnostic(&r.message)
				case "actions":
					if next, err := d.peek(); err != nil || next != '[' {
						r.emptyActions = false
						return false, err
					}
					r.emptyActions = true
					return true, acpReadArray(d, func() error {
						r.emptyActions = false
						return d.value(7)
					})
				default:
					return false, nil
				}
			})
		default:
			return false, nil
		}
	}
}

func (e acpReply) outcome() linkv1.TurnOutcome {
	if e.code == acpAuthRequired {
		return linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT
	}
	if e.code != 0 {
		return linkv1.TurnOutcome_TURN_OUTCOME_FAILED
	}
	if e.turn.severity == "error" {
		if e.turn.version == 1 && e.turn.category == "limit" && e.turn.emptyActions {
			return linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT
		}
		return linkv1.TurnOutcome_TURN_OUTCOME_FAILED
	}
	switch e.turn.stopReason {
	case "end_turn":
		return linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
	case "cancelled":
		return linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
	case "refusal":
		return linkv1.TurnOutcome_TURN_OUTCOME_REFUSED
	default:
		return linkv1.TurnOutcome_TURN_OUTCOME_FAILED
	}
}

type acpControlCredit struct {
	mu     sync.Mutex
	used   int
	report func(int)
}

func (c *acpControlCredit) Acquire(_ context.Context, size int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > maxPendingOutput-c.used {
		return errACPFrame
	}
	c.change(size)
	return nil
}

func (c *acpControlCredit) Release(size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.change(-size)
}

func (c *acpControlCredit) available() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maxPendingOutput - c.used
}

func (c *acpControlCredit) change(size int) {
	c.used += size
	if c.report != nil {
		c.report(c.used)
	}
}

func (*acpControlCredit) Text([]byte) error { return errACPFrame }

func (*acpControlCredit) Record(json.RawMessage) error { return errACPFrame }

type acpPermission struct {
	session string
	option  string
	title   string
	// allow is the option of kind allow_once, and server the MCP server that the adapter of
	// Claude Code marks the tool with. Only the tools of the runner's own server lgtm are allowed.
	allow  string
	server string
	// serverLost says that the mark of the MCP server was present but could not be read whole, and
	// serverNameLost the same of serverName. titleWhole says that the title was read whole and
	// screening left it unchanged. A tool named from a lost or changed text is not whole.
	// Issue 1904.
	serverLost, serverNameLost, titleWhole bool
	// The pinned Codex adapter marks an approval of an MCP tool with _meta.is_mcp_tool_approval.
	// callID is the toolCallId of its toolCall, and serverName the rawInput.serverName of a
	// request that names no call. codexCalls decides with them.
	mcpApproval bool
	callID      string
	serverName  string

	// The facts below describe a request that the runner holds for the owner. They are read only
	// for a proven turn. kind and name are the tool call's, input its rawInput, paths the paths of
	// its locations, text the first text of its content, and options every option of the request.
	kind, name string
	input      requestInput
	paths      []string
	pathsCut   bool
	text       string
	textCut    bool
	options    []requestOption
	optionsCut bool
}

func (p *acpPermission) read(d *acpDecoder, pending *acpPending) error {
	return acpReadFields(d, 1, func(key string) (bool, error) {
		switch key {
		case "sessionId":
			return true, d.discriminator(&p.session, 256)
		case "options":
			if pending == nil || !pending.proved {
				return false, nil
			}
			return true, p.readOptions(d)
		case "_meta":
			if pending == nil || !pending.proved {
				return false, nil
			}
			return true, acpReadFields(d, 2, func(key string) (bool, error) {
				if key != "is_mcp_tool_approval" {
					return false, nil
				}
				// The only JSON value that begins with t is true.
				next, err := d.peek()
				if err != nil {
					return true, err
				}
				p.mcpApproval = next == 't'
				return true, d.value(3)
			})
		case "toolCall":
			if pending == nil || !pending.proved {
				return false, nil
			}
			return true, acpReadFields(d, 2, func(key string) (bool, error) {
				switch key {
				case "_meta":
					return true, p.readToolMark(d)
				case "toolCallId":
					if next, err := d.peek(); err != nil || next != '"' {
						return false, err
					}
					id, err := d.boundedString(256, false)
					p.callID = id
					return true, err
				case "rawInput":
					return true, p.readRequestInput(d, 3)
				case "kind":
					return true, d.toolString(&p.kind, toolKindRead, 3)
				case "name":
					return true, d.toolString(&p.name, toolNameRead, 3)
				case "locations":
					return true, p.readRequestLocations(d, 3)
				case "content":
					return true, p.readRequestContent(d, 3)
				}
				if key != "title" || pending.output == nil {
					return false, nil
				}
				if next, err := d.peek(); err != nil || next != '"' {
					return false, err
				}
				title, whole, err := readACPPermissionTitle(d, pending.output.filter)
				p.title, p.titleWhole = title, whole
				return true, err
			})
		default:
			return false, nil
		}
	})
}

// readOptions reads the request's options. It keeps the first sixteen with their names, and
// finds the first option of the kind allow_once and the option of the kind reject_once that lets
// the turn continue among all of them. Both local and server denials use this choice.
// Codex can offer both cancel and decline as reject_once. Only decline continues the turn.
func (p *acpPermission) readOptions(d *acpDecoder) error {
	if next, err := d.peek(); err != nil || next != '[' {
		return d.value(2)
	}
	err := acpReadArray(d, func() error {
		keep := len(p.options) < requestOptionLimit
		var option requestOption
		err := acpReadFields(d, 3, func(key string) (bool, error) {
			switch key {
			case "optionId":
				value, err := d.boundedString(256, false)
				option.id = value
				return true, err
			case "kind":
				return true, d.discriminator(&option.kind, 32)
			case "name":
				if !keep {
					return false, nil
				}
				name, _, err := d.requestString(2*requestLabelLimit, 4)
				option.name = name
				return true, err
			default:
				return false, nil
			}
		})
		if option.kind == "reject_once" && (p.option == "" || option.id == "decline") {
			p.option = option.id
		}
		if option.kind == "allow_once" && p.allow == "" {
			p.allow = option.id
		}
		if keep {
			p.options = append(p.options, option)
		} else {
			p.optionsCut = true
		}
		return err
	})
	return err
}

// readACPPermissionTitle reads the title of a permission request, screened and at most 1,024
// bytes. It reports whether the title is whole: read in full and left unchanged by screening, so
// that a tool named by its title is the tool that the harness calls. Issue 1904.
func readACPPermissionTitle(d *acpDecoder, filter OutputFilter) (string, bool, error) {
	const subjectLimit = 1024
	if filter.NewText == nil {
		// Keep a whole short title so Display can screen it in one call.
		// A title that exceeds this bound requires a streaming filter.
		title := make([]byte, 0, outputRecordRoom)
		overflow := false
		err := d.stringValue(func(chunk []byte) error {
			if len(chunk) > cap(title)-len(title) {
				overflow = true
			}
			if !overflow {
				title = append(title, chunk...)
			}
			return nil
		})
		if filter.Display != nil {
			if overflow {
				return "", false, err
			}
			screened := filter.Display(string(title), subjectLimit)
			kept := screened[:outputPrefix([]byte(screened), subjectLimit)]
			return kept, kept == string(title), err
		}
		kept := title[:outputPrefix(title, subjectLimit)]
		return string(kept), !overflow && len(kept) == len(title), err
	}

	stream := filter.NewText()
	title := make([]byte, 0, subjectLimit)
	// raw keeps the title as read, so that a change of screening shows.
	raw := make([]byte, 0, subjectLimit)
	rawLong := false
	var input [acpTextChunk]byte
	used, full := 0, false
	keep := func(screened string) {
		space := subjectLimit - len(title)
		n := outputPrefix([]byte(screened), space)
		title = append(title, screened[:n]...)
		full = len(title) == subjectLimit || n < len(screened)
	}
	err := d.stringValue(func(chunk []byte) error {
		if len(raw)+len(chunk) > subjectLimit {
			rawLong = true
		} else {
			raw = append(raw, chunk...)
		}
		if full {
			return nil
		}
		if len(chunk) > len(input)-used {
			keep(stream.Push(input[:used]))
			used = 0
		}
		if !full {
			used += copy(input[used:], chunk)
		}
		return nil
	})
	if err == nil && !full {
		if used != 0 {
			keep(stream.Push(input[:used]))
		}
		if !full {
			keep(stream.Flush())
		}
	}
	return string(title), !full && !rawLong && string(raw) == string(title), err
}

func (s *acpSession) readPermission(ctx context.Context, reader *bufio.Reader, pending *acpPending) error {
	var output *acpTurnOutput
	if pending != nil && pending.proved {
		output = pending.output
	}
	if output != nil {
		if err := output.sink.Acquire(ctx, acpPermissionRoom); err != nil {
			return err
		}
	}
	control, err := readACPControlWithCredit(ctx, reader, acpPermissionMethod, pending, s.controlSink(pending), 0)
	if output != nil {
		// The parser has copied the title. Return its workspace before the sender charges the note.
		output.sink.Release(acpPermissionRoom)
	}
	if err != nil || !validACPRequestID(control.id) {
		return err
	}
	return s.answerPermission(ctx, pending, control.id, control.permission)
}

// answerPermission answers a request of the adapter. The runner holds a request for the owner
// and answers it later, except a call of its own tool server lgtm, which it allows, and a request
// that it refuses by itself, which leaves the note "permission refused" in the thread. A request
// outside an active proven turn is answered with the outcome cancelled.
func (s *acpSession) answerPermission(ctx context.Context, pending *acpPending, id json.RawMessage, request acpPermission) error {
	// The start's own tools are allowed at every level. OpenCode's automatic approval depends on the
	// level, so the write decides it again.
	own := s.allowsTool(pending, request)
	allowed := own || s.allowsOpenCode(&request)
	if !s.setup.globalChat && !allowed && s.holdPermission(ctx, pending, id, &request) {
		return nil
	}
	if pending.needsProof() || pending == nil || pending.output == nil {
		var endWrite context.CancelFunc
		ctx, endWrite = context.WithTimeout(ctx, cancelGrace)
		defer endWrite()
	}
	// The reader decides the note and the option. The outcome is decided at the write, after any
	// cancellation that was written before it.
	s.mu.Lock()
	active := pending != nil && pending.turn != nil && s.pending == pending && request.session == s.id
	unproved := active && !pending.proved
	cancelling := active && pending.cancelled
	s.mu.Unlock()
	// The note "permission refused" reports a refusal that the runner decided by itself. An allowed
	// call leaves no note, and neither does a request that a cancellation of the turn answers: the
	// thread already shows the cancellation, and the agent was not refused (issue 2399). A
	// cancellation written after this point still turns the answer into "cancelled" at the write.
	note := active && !unproved && !allowed && !cancelling
	err := s.readerWrite(ctx, func() any {
		s.mu.Lock()
		active := pending != nil && pending.turn != nil && s.pending == pending && request.session == s.id
		cancelled := !active || !pending.proved || pending.cancelled
		s.mu.Unlock()
		outcome := map[string]string{"outcome": "cancelled"}
		// The level is read here, because a change of it can pass while the answer waits (answerRequest).
		// A global chat without tools never allows: allowsTool needs the start's own tool server,
		// which only the dedicated Architecture agent has among global chats.
		option := s.refusalOption(&request)
		if own || allowed && s.allowsOpenCode(&request) {
			option = request.allow
		}
		if !cancelled && option != "" {
			outcome = map[string]string{"outcome": "selected", "optionId": option}
		}
		return map[string]any{
			"jsonrpc": "2.0", "id": id, "result": map[string]any{"outcome": outcome},
		}
	})
	if unproved {
		s.refuseFolder(ctx, pending, "request_before_start_report", "", true)
	}
	if err != nil || !note || pending.output == nil {
		return err
	}
	// Pass the copied title separately so JSON escaping cannot inflate the note's record.
	record, err := json.Marshal(map[string]any{
		"method": acpPermissionMethod,
		"params": map[string]string{"sessionId": request.session},
	})
	if err != nil {
		return errACPFrame
	}
	return pending.output.sink.recordWithTitles(record, acpVisibleTitles{permission: []byte(request.title)})
}

// allowsOpenCode reports whether the runner approves a request of OpenCode by itself at the level of
// now. OpenCode has no native automatic reviewer. Like the other edit-mode adapters it sends
// commands to Studio for approval.
func (s *acpSession) allowsOpenCode(request *acpPermission) bool {
	if s.harness != openCodeHarness || s.setup.globalChat || request.allow == "" {
		return false
	}
	q := &s.requests
	q.mu.Lock()
	level, call := q.level, q.calls[request.callID]
	q.mu.Unlock()
	action := classifyPermission(request, call)
	return !s.levelRefuses(action, level) && (level == linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS ||
		action == linkv1.RequestAction_REQUEST_ACTION_READ ||
		action == linkv1.RequestAction_REQUEST_ACTION_EDIT && level >= linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING)
}

type acpTurnOutput struct {
	readCtx  context.Context
	sink     *outputSink
	filter   OutputFilter
	cancel   context.CancelFunc
	finished chan error
	done     chan struct{}
	err      error
}

func newACPTurnOutput(opts OutputOptions) *acpTurnOutput {
	if opts.TryEmit == nil {
		return nil
	}
	parent := opts.lifetime
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	readCtx, cancelRead := context.WithCancel(ctx)
	out := &acpTurnOutput{
		readCtx:  readCtx,
		filter:   opts.Filter,
		cancel:   cancel,
		sink:     &outputSink{ctx: ctx, requests: make(chan outputRequest), filter: opts.Filter, checkoutPath: opts.checkoutPath, promotion: opts.promotion},
		finished: make(chan error, 1), done: make(chan struct{}),
	}
	// The turn ledger includes the session reader and bounds both control
	// and output frames. The first control report can also hold a path.
	sender := outputSender{ctx: ctx, opts: opts, cancelRead: cancelRead, credit: outputWorkspace + acpReadRoom + acpTurnProofRoom}
	if opts.Filter.NewText != nil {
		sender.stream = opts.Filter.NewText()
	}
	sender.reportCredit()
	go func() {
		defer close(out.done)
		defer cancel()
		defer cancelRead()
		out.err = sender.run(out.sink.requests, out.finished)
	}()
	return out
}

func (out *acpTurnOutput) discard() {
	if out != nil {
		out.cancel()
		<-out.done
	}
}

func (out *acpTurnOutput) finish(err error) error {
	if out == nil {
		return nil
	}
	select {
	case out.finished <- err:
	default:
	}
	<-out.done
	if out.err == io.EOF {
		return nil
	}
	return out.err
}
