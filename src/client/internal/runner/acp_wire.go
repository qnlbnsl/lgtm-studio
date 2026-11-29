package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// acpPreview lets the dispatcher read the bounded frame header without
// consuming any of the bytes that the streaming decoder will validate.
type acpPreview struct {
	reader *bufio.Reader
	offset int
	ended  bool
}

func (p *acpPreview) Read(dst []byte) (int, error) {
	if p.ended {
		return 0, io.EOF
	}
	if _, err := p.reader.Peek(p.offset + 1); err != nil {
		return 0, err
	}
	buffer, _ := p.reader.Peek(p.reader.Buffered())
	chunk := buffer[p.offset:]
	if newline := bytes.IndexByte(chunk, '\n'); newline >= 0 {
		chunk = chunk[:newline+1]
		p.ended = len(chunk) <= len(dst)
	}
	n := copy(dst, chunk)
	p.offset += n
	return n, nil
}

func acpHeader(reader *bufio.Reader) (method, session string, err error) {
	header := json.NewDecoder(&acpPreview{reader: reader})
	token, err := header.Token()
	if err != nil || token != json.Delim('{') {
		if err == io.EOF {
			return "", "", err
		}
		return "", "", errACPFrame
	}
	for header.More() {
		key, err := header.Token()
		if err != nil {
			return "", "", errACPFrame
		}
		switch key {
		case "method":
			if header.Decode(&method) != nil || method == "" {
				return "", "", nil
			}
			if method != "session/update" {
				return method, "", nil
			}
		case "params":
			if method == "session/update" {
				return method, acpUpdateSession(header), nil
			}
			return "", "", nil
		case "result", "error":
			return "", "", nil
		default:
			var skipped json.RawMessage
			if header.Decode(&skipped) != nil {
				return "", "", nil
			}
		}
	}
	return method, "", nil
}

func acpUpdateSession(header *json.Decoder) string {
	if token, err := header.Token(); err != nil || token != json.Delim('{') {
		return ""
	}
	for header.More() {
		key, err := header.Token()
		if err != nil {
			break
		}
		if key == "sessionId" {
			var session string
			if header.Decode(&session) == nil {
				return session
			}
			break
		}
		var skipped json.RawMessage
		if header.Decode(&skipped) != nil {
			break
		}
	}
	return ""
}

func (s *acpSession) readFrame(ctx context.Context, reader *bufio.Reader) error {
	method, session, err := acpHeader(reader)
	if err != nil {
		return err
	}
	s.mu.Lock()
	pending, id := s.pending, s.id
	s.mu.Unlock()
	if method == "session/update" {
		if pending == nil || pending.turn == nil || session != "" && session != id {
			return skipACPLine(reader)
		}
		if !pending.proved {
			s.failTurnProof(ctx, pending, acpFolderChanged, true)
			return skipACPLine(reader)
		}
		output := pending.output
		if output == nil {
			return skipACPLine(reader)
		}
		return readACPFrame(output.readCtx, reader, id, output.sink)
	}
	if method == acpPermissionMethod {
		return s.readPermission(ctx, reader, pending)
	}

	// Control frames never use the output sender or its credit. Skip
	// unused fields as they are read, even if they span many buffers.
	control, err := readACPControl(ctx, reader, method, pending)
	if err != nil {
		return err
	}
	switch control.method {
	case "":
		return s.handleReply(ctx, pending, control)
	case "session/update":
		// A frame can name its method after its parameters, beyond the preview.
		if pending.needsProof() && (control.startReport.session == "" || control.startReport.session == id) {
			s.failTurnProof(ctx, pending, acpFolderChanged, true)
			return nil
		}
	case acpPermissionMethod:
		if pending.needsProof() && validACPRequestID(control.id) {
			return s.answerPermission(ctx, pending, control.id, acpPermission{session: control.startReport.session})
		}
	case acpSDKMessageMethod:
		if !control.hasID && pending.needsProof() {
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
		return s.withWriter(ctx, func() error {
			return s.write(ctx, map[string]any{
				"jsonrpc": "2.0", "id": control.id,
				"error": map[string]any{"code": -32601, "message": "Method not found"},
			})
		})
	}
	return nil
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
}

func readACPControl(ctx context.Context, reader *bufio.Reader, method string, pending *acpPending) (acpControl, error) {
	control := acpControl{method: method}
	credit := acpControlCredit{}
	if pending.needsProof() {
		// Leave room for the reader, path scratch and copy, and the idle sender.
		credit.used = reader.Size() + acpLookahead + 2*acpReportedDirectoryLimit + outputWorkspace
	}
	d := acpDecoder{ctx: ctx, reader: reader, sink: &credit, skipRecording: true}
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
			err := acpReadValue(&d, 1, func(raw []byte) error {
				if len(raw) <= 256 {
					control.id = bytes.Clone(raw)
				}
				return nil
			})
			return true, err
		case "params":
			if method == acpPermissionMethod {
				return true, control.permission.read(&d, pending)
			}
			if pending.needsProof() && (control.method == acpSDKMessageMethod || control.method == "") {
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
			if control.method != "" || pending == nil ||
				len(control.id) != 0 && !acpReplyID(control.id, pending.id) {
				break
			}
			if key == "error" {
				control.reply.code = -32603
				return true, acpReadFields(&d, 1, func(key string) (bool, error) {
					if key != "code" {
						return false, nil
					}
					return true, acpReadValue(&d, 2, func(raw []byte) error {
						var code int
						if json.Unmarshal(raw, &code) == nil && code != 0 {
							control.reply.code = code
						}
						return nil
					})
				})
			}
			if pending.turn != nil {
				return true, control.reply.turn.read(&d)
			}
			return true, acpReadValue(&d, 1, func(raw []byte) error {
				// The reply takes the decoder's buffer instead of a second copy.
				// The deferred release clears the decoder's reference to it.
				control.reply.result = raw[:len(raw):len(raw)]
				return nil
			})
		}
		return false, nil
	})
	if err != nil || version != "2.0" {
		return acpControl{}, errACPFrame
	}
	if next, err := d.space(); err != nil || next != '\n' {
		return acpControl{}, errACPFrame
	}
	return control, d.expect('\n')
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

func acpReplyID(raw json.RawMessage, expected uint64) bool {
	var id uint64
	return len(raw) != 0 && json.Unmarshal(raw, &id) == nil && id == expected
}

func validACPRequestID(id json.RawMessage) bool {
	return len(id) != 0 && (id[0] == '"' || id[0] == '-' || id[0] >= '0' && id[0] <= '9')
}

func (s *acpSession) handleReply(ctx context.Context, pending *acpPending, control acpControl) error {
	if pending == nil || !acpReplyID(control.id, pending.id) {
		return nil
	}
	if pending.turn == nil {
		select {
		case pending.reply <- control.reply:
		default:
		}
		return nil
	}
	if !pending.proved && control.reply.code == 0 {
		// A result ended the turn without the required start report.
		s.failTurnProof(ctx, pending, acpFolderChanged, false)
		return nil
	}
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
		if !pending.proved && pending.onProof != nil {
			reason := acpSetupFailed
			if outcome == linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT {
				reason = acpSignedOut
			}
			pending.onProof(reason)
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
	case report.session != id || !acpReportedDirectoryMatches(s.dir, report.cwd):
		s.failTurnProof(ctx, pending, acpFolderChanged, true)
	case !report.clean():
		s.failTurnProof(ctx, pending, acpAdapterMissing, true)
	default:
		pending.proved = true
		if pending.onProof != nil {
			pending.onProof(nil)
		}
	}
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
	emptyActions bool
}

func (r *acpTurnResult) read(d *acpDecoder) error {
	return acpReadFields(d, 1, func(key string) (bool, error) {
		switch key {
		case "stopReason":
			return true, d.discriminator(&r.stopReason, 32)
		case "_meta":
			return true, acpReadFields(d, 2, func(key string) (bool, error) {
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
			return true, acpReadValue(d, 5, func(raw []byte) error {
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

type acpControlCredit struct{ used int }

func (c *acpControlCredit) Acquire(_ context.Context, size int) error {
	if size > maxPendingOutput-c.used {
		return errACPFrame
	}
	c.used += size
	return nil
}

func (c *acpControlCredit) Release(size int) { c.used -= size }

func (*acpControlCredit) Text([]byte) error { return errACPFrame }

func (*acpControlCredit) Record(json.RawMessage) error { return errACPFrame }

type acpPermission struct {
	session string
	option  string
	title   string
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
		case "toolCall":
			if pending == nil || !pending.proved || pending.output == nil {
				return false, nil
			}
			return true, acpReadFields(d, 2, func(key string) (bool, error) {
				if key != "title" {
					return false, nil
				}
				if next, err := d.peek(); err != nil || next != '"' {
					return false, err
				}
				title, err := readACPPermissionTitle(d, pending.output.filter)
				p.title = title
				return true, err
			})
		default:
			return false, nil
		}
	})
}

func (p *acpPermission) readOptions(d *acpDecoder) error {
	if next, err := d.peek(); err != nil || next != '[' {
		return d.value(2)
	}
	return acpReadArray(d, func() error {
		if p.option != "" {
			return d.value(3)
		}
		var id, kind string
		err := acpReadFields(d, 3, func(key string) (bool, error) {
			switch key {
			case "optionId":
				value, err := d.boundedString(256, false)
				id = value
				return true, err
			case "kind":
				return true, d.discriminator(&kind, 32)
			default:
				return false, nil
			}
		})
		if kind == "reject_once" {
			p.option = id
		}
		return err
	})
}

func readACPPermissionTitle(d *acpDecoder, filter OutputFilter) (string, error) {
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
				return "", err
			}
			screened := filter.Display(string(title), subjectLimit)
			return screened[:outputPrefix([]byte(screened), subjectLimit)], err
		}
		return string(title[:outputPrefix(title, subjectLimit)]), err
	}

	stream := filter.NewText()
	title := make([]byte, 0, subjectLimit)
	var input [acpTextChunk]byte
	used, full := 0, false
	keep := func(screened string) {
		space := subjectLimit - len(title)
		n := outputPrefix([]byte(screened), space)
		title = append(title, screened[:n]...)
		full = len(title) == subjectLimit || n < len(screened)
	}
	err := d.stringValue(func(chunk []byte) error {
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
	return string(title), err
}

func (s *acpSession) readPermission(ctx context.Context, reader *bufio.Reader, pending *acpPending) error {
	var output *acpTurnOutput
	if pending != nil && pending.proved {
		output = pending.output
	}
	if output != nil {
		const permissionRoom = outputRecordRoom + acpLookahead
		if err := output.sink.Acquire(ctx, permissionRoom); err != nil {
			return err
		}
		defer output.sink.Release(permissionRoom)
	}
	control, err := readACPControl(ctx, reader, acpPermissionMethod, pending)
	if err != nil || !validACPRequestID(control.id) {
		return err
	}
	return s.answerPermission(ctx, pending, control.id, control.permission)
}

func (s *acpSession) answerPermission(ctx context.Context, pending *acpPending, id json.RawMessage, request acpPermission) error {
	note, unproved := false, false
	if pending.needsProof() || pending == nil || pending.output == nil {
		var endWrite context.CancelFunc
		ctx, endWrite = context.WithTimeout(ctx, cancelGrace)
		defer endWrite()
	}
	err := s.withWriter(ctx, func() error {
		s.mu.Lock()
		active := pending != nil && pending.turn != nil && s.pending == pending && request.session == s.id
		unproved = active && !pending.proved
		cancelled := !active || unproved || pending.cancelled
		s.mu.Unlock()

		outcome := map[string]string{"outcome": "cancelled"}
		if !cancelled && request.option != "" {
			outcome = map[string]string{"outcome": "selected", "optionId": request.option}
		}
		note = active && !unproved
		return s.write(ctx, map[string]any{
			"jsonrpc": "2.0", "id": id, "result": map[string]any{"outcome": outcome},
		})
	})
	if unproved {
		s.failTurnProof(ctx, pending, acpFolderChanged, true)
	}
	if err != nil || !note || pending.output == nil {
		return err
	}
	// The ordered sender receives only the fields needed for the note.
	record, err := json.Marshal(map[string]any{
		"method": acpPermissionMethod,
		"params": map[string]any{
			"sessionId": request.session, "toolCall": map[string]string{"title": request.title},
		},
	})
	if err != nil {
		return errACPFrame
	}
	return pending.output.sink.Record(record)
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
		sink:     &outputSink{ctx: ctx, requests: make(chan outputRequest)},
		finished: make(chan error, 1), done: make(chan struct{}),
	}
	sender := outputSender{ctx: ctx, opts: opts, cancelRead: cancelRead, credit: outputWorkspace}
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
