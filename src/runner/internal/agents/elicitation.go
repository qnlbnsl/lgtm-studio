package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// A harness asks the owner a question with the ACP request elicitation/create. The runner
// announces the capability of a form elicitation in initialize, holds a harness's form for the
// owner, reports it with RequestAsked, and answers it with the owner's answers. It declines every
// other elicitation, also one from a tool server. The permissions design of 2026-12-01 describes it
// in "Questions of a harness".
//
// Both pinned adapters send a harness's question as a form that names the tool call it belongs
// to: Claude Code 0.113.0 for its tool AskUserQuestion, and Codex 2.12.1 for its request for user
// input. A form of a tool server, a URL elicitation and Claude Code's question about a fallback
// model name no tool call, so the runner declines them.
const (
	acpElicitationMethod = "elicitation/create"

	questionCount            = 4
	questionOptionCount      = 8
	questionMessageLimit     = 4096
	questionHeaderLimit      = 128
	questionTextLimit        = 2048
	questionLabelLimit       = 256
	questionDescriptionLimit = 1024
	questionAnswerLimit      = 4096
	// questionFieldCount bounds the fields of a form: a question and its field of the owner's own
	// text each.
	questionFieldCount = 2 * questionCount
	// questionKeyLimit bounds a field's key, and questionValueLimit an option's value. The runner
	// writes both back to the adapter unchanged, so a longer one makes the form unknown.
	questionKeyLimit   = 256
	questionValueLimit = 1024
)

// acpElicitation is what the runner reads from a request elicitation/create.
type acpElicitation struct {
	extension  string
	id         json.RawMessage
	session    string
	mode       string
	toolCallID string
	message    string
	schemaType string
	fields     []elicitationField
	// unknown says that the form holds something that the runner does not accept.
	unknown bool
}

// elicitationField is one property of a form's requested schema.
type elicitationField struct {
	key                string
	kind               string // the JSON Schema type: "string" or "array"
	title, description string
	// choices says that the field offers options, in oneOf or in items.anyOf.
	choices bool
	options []elicitationOption
	// own says that the field is the owner's own text of the question named by question. Both
	// pinned adapters mark it with _meta.jetbrains.air.customAnswer for an AIR runner.
	own      bool
	question string
}

type elicitationOption struct {
	value, title, description string
}

// heldQuestion is what the runner needs to answer a held form: its questions in order.
type heldQuestion struct {
	fields    []questionField
	extension string
}

// questionField names the form's fields of one question, and the values of its options.
type questionField struct {
	key string
	// own is the key of the field of the owner's own text, or empty.
	own string
	// free says that the question is answered with text only.
	free     bool
	multiple bool
	values   []string
}

// readElicitation reads a request elicitation/create and answers it: it holds a harness's form
// for the owner, or declines it, or cancels it outside an active proven turn.
func (s *acpSession) readElicitation(ctx context.Context, reader *bufio.Reader, pending *acpPending) error {
	request, err := readACPElicitation(ctx, reader, &s.controlCredit)
	if err != nil {
		return err
	}
	if !validACPRequestID(request.id) {
		return nil
	}
	if s.holdQuestion(ctx, pending, &request) {
		return nil
	}
	s.mu.Lock()
	active := pending != nil && pending.turn != nil && s.pending == pending && request.session == s.id
	unproved := active && !pending.proved
	cancelled := !active || unproved || pending.cancelled
	s.mu.Unlock()
	if pending.needsProof() || pending == nil || pending.output == nil {
		var endWrite context.CancelFunc
		ctx, endWrite = context.WithTimeout(ctx, cancelGrace)
		defer endWrite()
	}
	action := "decline"
	if cancelled {
		action = "cancel"
	}
	err = s.readerWrite(ctx, func() any {
		return map[string]any{"jsonrpc": "2.0", "id": request.id, "result": map[string]any{"action": action}}
	})
	if unproved {
		s.refuseFolder(ctx, pending, "request_before_start_report", "", true)
	}
	return err
}

// holdQuestion reports a harness's form that the owner answers and holds it until the answer. It
// returns false when the runner must answer the form itself: the form is not one it accepts, the
// turn is not active, the agent already waits on sixteen requests, or no report of it could be
// numbered.
func (s *acpSession) holdQuestion(ctx context.Context, pending *acpPending, request *acpElicitation) bool {
	q := &s.requests
	q.mu.Lock()
	turn := q.turn
	full := len(q.held) >= requestHeldLimit
	q.mu.Unlock()
	if full || turn.emit == nil {
		return false
	}
	asked, question := s.describeQuestion(request)
	if asked == nil {
		return false
	}
	held := &heldRequest{id: bytes.Clone(request.id), turn: turn.number, question: question}
	var item *string
	if pending != nil && pending.output != nil {
		item = pending.output.sink.toolItem(request.toolCallID)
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
		ItemId: item, Body: &linkv1.RequestAsked_Question{Question: asked},
	}
	fitQuestionAsked(report)
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RequestAsked{RequestAsked: report}}
	if turn.emit(ctx, event) != nil {
		// The owner cannot see the form, so the runner declines it, unless the end of its turn
		// answered it already.
		return !q.release(held.number)
	}
	return true
}

// describeQuestion builds the report of a harness's form and what the runner needs to answer it.
// It returns nil for a form that the runner declines: one that names no tool call, that holds no
// question or more than four, a question with more than eight options or of a shape that the
// runner does not know, or a field of the owner's own text without its question.
func (s *acpSession) describeQuestion(request *acpElicitation) (*linkv1.QuestionAsked, *heldQuestion) {
	if request.unknown || request.mode != "form" || request.toolCallID == "" || request.schemaType != "object" {
		return nil, nil
	}
	own := make(map[string]string)
	for _, field := range request.fields {
		if !field.own {
			continue
		}
		if field.kind != "string" || field.choices || field.question == "" || own[field.question] != "" {
			return nil, nil
		}
		own[field.question] = field.key
	}

	asked := &linkv1.QuestionAsked{}
	asked.Message, _ = s.requestDisplay(request.message, questionMessageLimit)
	held := &heldQuestion{extension: request.extension}
	for _, field := range request.fields {
		if field.own {
			continue
		}
		if len(held.fields) == questionCount {
			return nil, nil
		}
		answer := questionField{key: field.key, own: own[field.key]}
		switch {
		case field.kind == "string" && !field.choices:
			answer.free = true
		case field.kind == "string" || field.kind == "array":
			answer.multiple = field.kind == "array"
			if len(field.options) == 0 || len(field.options) > questionOptionCount {
				return nil, nil
			}
		default:
			return nil, nil
		}
		if answer.free && answer.own != "" {
			return nil, nil
		}
		delete(own, field.key)

		question := &linkv1.Question{Multiple: answer.multiple, OwnText: answer.free || answer.own != ""}
		// Claude Code's form names a question's header in title and its text in description, and
		// leaves the text of a single question in the message. Codex's form names the question in
		// title and its header in description.
		header, text := field.title, field.description
		if profile := harnessProfileOf(s.harness); profile != nil && profile.questionInTitle {
			header, text = field.description, field.title
		}
		if text == "" && len(request.fields)-len(request.ownFields()) == 1 {
			text = request.message
		}
		if text == "" {
			text, header = header, ""
		}
		question.Header, _ = s.requestDisplay(header, questionHeaderLimit)
		question.Text, _ = s.requestDisplay(text, questionTextLimit)
		if question.Text == "" {
			return nil, nil
		}
		for _, option := range field.options {
			label := option.title
			if label == "" {
				label = option.value
			}
			shown := &linkv1.QuestionOption{}
			shown.Label, _ = s.requestDisplay(label, questionLabelLimit)
			shown.Description, _ = s.requestDisplay(option.description, questionDescriptionLimit)
			if shown.Label == "" {
				return nil, nil
			}
			question.Options = append(question.Options, shown)
			answer.values = append(answer.values, option.value)
		}
		asked.Questions = append(asked.Questions, question)
		held.fields = append(held.fields, answer)
	}
	// A field of the owner's own text names a question of the form.
	if len(own) != 0 || len(held.fields) == 0 {
		return nil, nil
	}
	return asked, held
}

// ownFields returns the fields of the owner's own text.
func (request *acpElicitation) ownFields() []elicitationField {
	var own []elicitationField
	for _, field := range request.fields {
		if field.own {
			own = append(own, field)
		}
	}
	return own
}

// fitQuestionAsked keeps a report within its limit. The descriptions of options go first, from
// the last question's last option, and then the message.
func fitQuestionAsked(report *linkv1.RequestAsked) {
	asked := report.GetQuestion()
	if asked == nil {
		return
	}
	for i := len(asked.Questions) - 1; i >= 0 && proto.Size(report) > requestAskedLimit; i-- {
		options := asked.Questions[i].Options
		for j := len(options) - 1; j >= 0 && proto.Size(report) > requestAskedLimit; j-- {
			options[j].Description = ""
		}
	}
	if proto.Size(report) > requestAskedLimit {
		asked.Message = ""
	}
}

// content returns the content of an accepted form for the owner's answers. It reports false when
// the form does not offer the answers: a count other than one answer for each question, an option
// that does not exist or that repeats, more than one option of a single choice, or text for a
// question without text of the owner's own.
func (h *heldQuestion) content(answers *linkv1.QuestionAnswers) (map[string]any, bool) {
	if answers == nil || len(answers.GetAnswers()) != len(h.fields) {
		return nil, false
	}
	content := make(map[string]any)
	for i, field := range h.fields {
		answer := answers.GetAnswers()[i]
		options := answer.GetOptions()
		if field.free && len(options) != 0 || !field.multiple && len(options) > 1 {
			return nil, false
		}
		var picks []string
		for k, option := range options {
			if int(option) >= len(field.values) {
				return nil, false
			}
			for _, earlier := range options[:k] {
				if earlier == option {
					return nil, false
				}
			}
			picks = append(picks, field.values[option])
		}
		switch {
		case field.multiple && len(picks) != 0:
			content[field.key] = picks
		case len(picks) == 1:
			content[field.key] = picks[0]
		}
		text := answer.GetText()
		if len(text) > questionAnswerLimit {
			return nil, false
		}
		if text == "" {
			continue
		}
		switch {
		case field.free:
			content[field.key] = text
		case field.own != "":
			content[field.own] = text
		default:
			return nil, false
		}
	}
	return content, true
}

// answerQuestion writes the owner's answers to a held form. A form that does not offer the answer
// is declined, so that it no longer waits, and the answer fails.
func (s *acpSession) answerQuestion(ctx context.Context, held *heldRequest, answer *linkv1.AnswerRequest) (bool, error) {
	if held.question.extension != "" {
		result, offered := held.question.cursorAnswer(answer)
		err := s.writeElicitationResult(ctx, held.id, result)
		return offered && err == nil, err
	}
	content, offered := held.question.content(answer.GetAnswers())
	result := map[string]any{"action": "decline"}
	if offered {
		result = map[string]any{"action": "accept", "content": content}
	}
	err := s.writeElicitationResult(ctx, held.id, result)
	return offered && err == nil, err
}

// writeHeldCancel answers a held request with the outcome cancelled, in the shape of its request.
func (s *acpSession) writeHeldCancel(ctx context.Context, held *heldRequest) error {
	return s.withWriter(ctx, func() error { return s.write(ctx, heldCancelFrame(held)) })
}

// heldCancelFrame is the answer with the outcome cancelled to a held request.
func heldCancelFrame(held *heldRequest) map[string]any {
	result := map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
	if held.question != nil {
		if held.question.extension != "" {
			result = cursorOutcome("cancelled")
		} else {
			result = map[string]any{"action": "cancel"}
		}
	}
	return map[string]any{"jsonrpc": "2.0", "id": held.id, "result": result}
}

func (s *acpSession) writeElicitationResult(ctx context.Context, id json.RawMessage, result map[string]any) error {
	return s.withWriter(ctx, func() error {
		return s.write(ctx, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	})
}

// readACPElicitation reads one frame of the request elicitation/create. It keeps the texts, the
// fields and the options that a harness's form needs, and marks the form unknown when a part of
// it exceeds the runner's limits.
func readACPElicitation(ctx context.Context, reader *bufio.Reader, credit acpFrameSink) (acpElicitation, error) {
	var request acpElicitation
	d := acpDecoder{ctx: ctx, reader: reader, sink: credit, skipRecording: true}
	var version string
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "jsonrpc":
			return true, d.discriminator(&version, 3)
		case "id":
			return true, acpReadScalar(&d, 1, func(raw []byte) error {
				request.id = bytes.Clone(raw)
				return nil
			})
		case "params":
			return true, request.readParams(&d)
		}
		return false, nil
	})
	if err != nil || version != "2.0" {
		return acpElicitation{}, errACPFrame
	}
	if next, err := d.space(); err != nil || next != '\n' {
		return acpElicitation{}, errACPFrame
	}
	if err := d.expect('\n'); err != nil {
		return acpElicitation{}, errACPFrame
	}
	return request, nil
}

func (request *acpElicitation) readParams(d *acpDecoder) error {
	return acpReadFields(d, 1, func(key string) (bool, error) {
		var err error
		switch key {
		case "sessionId":
			request.session, err = d.boundedString(256, false)
		case "mode":
			request.mode, err = d.boundedString(32, false)
		case "toolCallId":
			request.toolCallID, err = request.key(d, 256, 2)
		case "message":
			request.message, _, err = d.requestString(2*questionMessageLimit, 2)
		case "requestedSchema":
			err = acpReadFields(d, 2, func(key string) (bool, error) {
				switch key {
				case "type":
					return true, d.discriminator(&request.schemaType, 16)
				case "properties":
					return true, request.readProperties(d)
				}
				return false, nil
			})
		default:
			return false, nil
		}
		return true, err
	})
}

// key reads a string that the runner writes back or compares unchanged. A longer, lossy or absent
// string makes the form unknown.
func (request *acpElicitation) key(d *acpDecoder, limit, depth int) (string, error) {
	if next, err := d.peek(); err != nil || next != '"' {
		request.unknown = true
		return "", d.value(depth)
	}
	value, cut, err := d.requestString(limit, depth)
	if cut || d.lossyString || value == "" {
		request.unknown = true
		return "", err
	}
	return value, err
}

// readProperties reads the fields of the requested schema. Their keys can be longer than the keys
// that acpReadFields keeps, so this reads the object itself.
func (request *acpElicitation) readProperties(d *acpDecoder) error {
	if next, err := d.peek(); err != nil || next != '{' {
		request.unknown = true
		return d.value(3)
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
		key, err := request.key(d, questionKeyLimit, 4)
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
		if len(request.fields) == questionFieldCount {
			request.unknown = true
			if err := d.value(4); err != nil {
				return err
			}
		} else {
			field := elicitationField{key: key}
			if err := request.readField(d, &field); err != nil {
				return err
			}
			request.fields = append(request.fields, field)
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

func (request *acpElicitation) readField(d *acpDecoder, field *elicitationField) error {
	return acpReadFields(d, 4, func(key string) (bool, error) {
		var err error
		switch key {
		case "type":
			field.kind, err = d.boundedString(16, false)
		case "title":
			field.title, _, err = d.requestString(2*questionTextLimit, 5)
		case "description":
			field.description, _, err = d.requestString(2*questionTextLimit, 5)
		case "oneOf":
			field.choices = true
			err = request.readOptions(d, field, 5)
		case "items":
			err = acpReadFields(d, 5, func(key string) (bool, error) {
				if key != "anyOf" {
					return false, nil
				}
				field.choices = true
				return true, request.readOptions(d, field, 6)
			})
		case "enum":
			// A plain enum gives no titles. Neither pinned adapter sends one for a harness's
			// question.
			request.unknown = true
			return false, nil
		case "_meta":
			err = acpReadFields(d, 5, func(key string) (bool, error) {
				switch key {
				case "jetbrains":
					return true, acpReadFields(d, 6, func(key string) (bool, error) {
						if key != "air" {
							return false, nil
						}
						return true, acpReadFields(d, 7, func(key string) (bool, error) {
							if key != "customAnswer" {
								return false, nil
							}
							return true, field.readCustomAnswer(d, request)
						})
					})
				case "codex":
					return true, acpReadFields(d, 6, func(key string) (bool, error) {
						if key != "questionId" || field.question != "" {
							return false, nil
						}
						id, err := request.key(d, questionKeyLimit, 7)
						field.question = id
						return true, err
					})
				}
				return false, nil
			})
		default:
			return false, nil
		}
		return true, err
	})
}

// readCustomAnswer reads the AIR mark of a field of the owner's own text. Claude Code's mark is an
// object that names the question. Codex's mark is true, and its question is in
// _meta.codex.questionId.
func (field *elicitationField) readCustomAnswer(d *acpDecoder, request *acpElicitation) error {
	next, err := d.peek()
	if err != nil {
		return err
	}
	switch next {
	case 't':
		field.own = true
		return d.value(8)
	case '{':
		field.own = true
		return acpReadFields(d, 8, func(key string) (bool, error) {
			if key != "questionId" {
				return false, nil
			}
			id, err := request.key(d, questionKeyLimit, 9)
			field.question = id
			return true, err
		})
	}
	return d.value(8)
}

// readOptions reads the options of oneOf or of items.anyOf. An option's value must be a string,
// because the runner writes it back as the answer.
func (request *acpElicitation) readOptions(d *acpDecoder, field *elicitationField, depth int) error {
	if next, err := d.peek(); err != nil || next != '[' {
		request.unknown = true
		return d.value(depth)
	}
	return acpReadArray(d, func() error {
		var option elicitationOption
		hasValue := false
		err := acpReadFields(d, depth+1, func(key string) (bool, error) {
			var err error
			switch key {
			case "const":
				hasValue = true
				option.value, err = request.key(d, questionValueLimit, depth+2)
			case "title":
				option.title, _, err = d.requestString(2*questionLabelLimit, depth+2)
			case "description":
				option.description, _, err = d.requestString(2*questionDescriptionLimit, depth+2)
			default:
				return false, nil
			}
			return true, err
		})
		if !hasValue {
			request.unknown = true
		}
		if len(field.options) == questionOptionCount {
			request.unknown = true
		} else {
			field.options = append(field.options, option)
		}
		return err
	})
}
