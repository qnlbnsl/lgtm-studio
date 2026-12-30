package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	acpMaxDepth  = 32
	acpMaxRecord = 32 << 10
	// A control value grows once from a small prefix. This leaves room
	// for large replies while the old and new buffers overlap.
	acpControlPrefix          = 128
	acpControlRecord          = 60 << 10
	acpTextChunk              = 256
	acpLookahead              = 1024
	acpTextToken              = utf8.UTFMax * len("\uFFFD")
	acpReportedDirectoryLimit = 8192
)

var errACPFrame = errors.New("The agent returned an invalid protocol frame.")

// The sink borrows slices through each call. It charges any retained copy
// independently of the decoder's temporary storage.
type acpFrameSink interface {
	Acquire(context.Context, int) error
	Release(int)
	Text([]byte) error
	Record(json.RawMessage) error
}

func readACPFrame(ctx context.Context, reader *bufio.Reader, sessionID string, sink acpFrameSink) error {
	reserved := reader.Size() + acpLookahead
	if reserved >= maxPendingOutput {
		return errACPFrame
	}
	if err := sink.Acquire(ctx, reserved); err != nil {
		return err
	}
	defer sink.Release(reserved)
	return decodeACPFrame(ctx, reader, sessionID, sink)
}

// decodeACPFrame uses reader and lookahead credit already held by the caller.
func decodeACPFrame(ctx context.Context, reader *bufio.Reader, sessionID string, sink acpFrameSink) error {
	return decodeACPFrameObserved(ctx, reader, sessionID, sink, nil)
}

// decodeACPFrameObserved decodes a frame like decodeACPFrame. An output frame's tool details go to
// observe before the frame is recorded, so that the session remembers the kind of each tool call
// that a later permission request names.
func decodeACPFrameObserved(ctx context.Context, reader *bufio.Reader, sessionID string, sink acpFrameSink, observe func(*toolFrame)) error {
	// The output sender only needs display fields. A protocol dispatcher
	// can still receive permission options and other request parameters.
	output, outputOnly := sink.(*outputSink)
	d := acpDecoder{ctx: ctx, reader: reader, sink: sink, sessionID: sessionID, outputOnly: outputOnly, frameRecord: true}
	defer d.releaseRecord()
	if outputOnly {
		defer func() {
			if cap(d.heldTool) > 0 {
				output.Release(cap(d.heldTool))
			}
			// Even a discarded frame must not supply the next call's identity.
			output.frame = toolFrame{}
		}()
	}
	defer func() {
		titleCredit := cap(d.titles.tool) + cap(d.titles.permission)
		if titleCredit != 0 {
			sink.Release(titleCredit)
		}
	}()
	if _, err := d.space(); err != nil {
		if err == io.EOF {
			return io.EOF
		}
		return errACPFrame
	}
	if err := d.object(acpEnvelope, 0); err != nil {
		return d.frameError(err)
	}
	next, err := d.space()
	if err != nil || next != '\n' || d.version != "2.0" {
		return errACPFrame
	}
	if _, err := d.read(); err != nil {
		return d.frameError(err)
	}
	if outputOnly && observe != nil {
		observe(&output.frame)
	}
	if d.streaming || d.discard {
		return nil
	}
	if d.recordOverflow || !json.Valid(d.record) {
		return errACPFrame
	}
	if d.deferredText != 0 {
		if d.method != "session/update" || d.hasID || d.session == "" || d.update == "" || d.content == "" {
			return errACPFrame
		}
		if d.session != sessionID || d.update != "agent_message_chunk" || d.content != "text" {
			return nil
		}
		// Read the validated string from the already charged record. This uses the
		// same Unicode handling, screening and output credits as the streaming path.
		d.reader = bufio.NewReaderSize(bytes.NewReader(d.record[d.deferredText:]), acpTextChunk)
		d.streaming = true
		if err := d.streamText(); err != nil {
			return d.frameError(err)
		}
		return nil
	}
	if outputOnly {
		if output.promotion != nil && d.method == "session/update" && d.session == sessionID &&
			(d.update == "tool_call" || d.update == "tool_call_update") {
			output.promotion.observe(ctx, output.frame, d.promotion)
		}
		if d.heldTool != nil && !output.frame.omitted && (d.update == "tool_call" || d.update == "tool_call_update") {
			// Transfer the charged buffer only after the update names its kind and call.
			if err := output.request(outputRequest{kind: outputToolBegin, begin: output.frame.begin(&d), bytes: d.heldTool}); err != nil {
				return err
			}
			d.heldTool = nil
		}
		return output.recordWithTitles(d.record, d.titles)
	}
	return sink.Record(d.record)
}

type acpObject uint8

const (
	acpUnclassified acpObject = iota
	acpEnvelope
	acpParams
	acpUpdate
	acpContent
	acpPermissionTool
)

type acpDecoder struct {
	ctx        context.Context
	reader     acpByteReader
	sink       acpFrameSink
	sessionID  string
	outputOnly bool
	// The record of an output frame keeps the 32-kibibyte cap. Without it,
	// the decoder retains a control value within the control record limit.
	frameRecord bool

	record         []byte
	recordFixed    bool
	titles         acpVisibleTitles
	recordOverflow bool
	skipRecording  bool
	lossyString    bool // The most recent decoded string required replacement characters.
	streaming      bool
	deferredText   int
	discard        bool
	version        string
	method         string
	session        string
	update         string
	content        string
	hasID          bool
	beforeRefill   func() error
	promotion      promotionFrame
	heldTool       []byte
}

type acpByteReader interface {
	Buffered() int
	Peek(int) ([]byte, error)
	ReadByte() (byte, error)
}

func (d *acpDecoder) frameError(err error) error {
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	if errors.Is(err, errOutputCheckpoint) {
		return err
	}
	return errACPFrame
}

func (d *acpDecoder) releaseRecord() {
	if size := cap(d.record); size != 0 {
		d.record = nil
		d.sink.Release(size)
	}
}

func (d *acpDecoder) read() (byte, error) {
	if err := d.beforeRead(1); err != nil {
		return 0, err
	}
	b, err := d.reader.ReadByte()
	if err != nil {
		return 0, err
	}
	return b, d.recordByte(b)
}

func (d *acpDecoder) recordByte(b byte) error {
	if d.streaming || d.discard || d.recordOverflow || d.skipRecording {
		return nil
	}
	if len(d.record) == cap(d.record) {
		old := cap(d.record)
		if d.recordFixed {
			d.recordOverflow = true
			return nil
		}
		if d.frameRecord && old == acpMaxRecord {
			if d.deferredText != 0 || d.method != "session/update" || d.update != "" && d.update != "agent_message_chunk" {
				return errACPFrame
			}
			d.recordOverflow = true
			d.releaseRecord()
			return nil
		}
		size := max(512, old*2)
		switch {
		case d.frameRecord && old == 8192:
			size = acpMaxRecord
		case !d.frameRecord && old == 0:
			size = acpControlPrefix
		case !d.frameRecord && old == acpControlPrefix:
			size = acpControlRecord
			if credit, ok := d.sink.(*acpControlCredit); ok {
				size = min(size, credit.available())
			}
			if size <= old {
				return errACPFrame
			}
		case !d.frameRecord:
			return errACPFrame
		}
		// The old buffer stays charged until its bytes are copied, so the
		// charge of each step is the old and the new size together.
		if err := d.sink.Acquire(d.ctx, size); err != nil {
			return err
		}
		copyBuffer := make([]byte, len(d.record), size)
		copy(copyBuffer, d.record)
		d.releaseRecord()
		d.record = copyBuffer
	}
	d.record = append(d.record, b)
	return nil
}

func (d *acpDecoder) beforeRead(n int) error {
	// The reader already holds credit for buffered bytes. A stop only
	// prevents a refill, including after a flush that had to wait for room.
	if d.reader.Buffered() >= n {
		return nil
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if d.beforeRefill != nil {
		if err := d.beforeRefill(); err != nil {
			return err
		}
	}
	return d.ctx.Err()
}

func (d *acpDecoder) peekBytes(n int) ([]byte, error) {
	if err := d.beforeRead(n); err != nil {
		return nil, err
	}
	return d.reader.Peek(n)
}

func (d *acpDecoder) peek() (byte, error) {
	b, err := d.peekBytes(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (d *acpDecoder) space() (byte, error) {
	for {
		b, err := d.peek()
		if err != nil || b != ' ' && b != '\t' && b != '\r' {
			return b, err
		}
		if _, err := d.read(); err != nil {
			return 0, err
		}
	}
}

func (d *acpDecoder) expect(want byte) error {
	got, err := d.read()
	if err != nil {
		return err
	}
	if got != want {
		return errACPFrame
	}
	return nil
}

func (d *acpDecoder) object(kind acpObject, depth int) error {
	if depth >= acpMaxDepth {
		return errACPFrame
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
	var seen uint8
	for {
		var key string
		if kind == acpUnclassified {
			err = d.stringValue(nil)
		} else {
			key, err = d.boundedString(32, false)
		}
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
		field := acpField(kind, key)
		if field != 0 && seen&field != 0 {
			return errACPFrame
		}
		seen |= field
		if err := d.field(kind, key, depth+1); err != nil {
			return err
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

func acpField(kind acpObject, key string) uint8 {
	switch kind {
	case acpEnvelope:
		switch key {
		case "jsonrpc":
			return 1
		case "method":
			return 2
		case "params":
			return 4
		case "id":
			return 8
		case "result":
			return 16
		case "error":
			return 32
		}
	case acpParams:
		switch key {
		case "sessionId":
			return 1
		case "update":
			return 2
		}
	case acpUpdate:
		switch key {
		case "sessionUpdate":
			return 1
		case "content":
			return 2
		}
	case acpContent:
		switch key {
		case "type":
			return 1
		case "text":
			return 2
		}
	}
	return 0
}

func (d *acpDecoder) field(kind acpObject, key string, depth int) error {
	if kind == acpUpdate {
		if handled, err := d.toolDetail(key, depth); handled {
			return err
		}
	}
	if d.ignoresField(kind, key) {
		return d.skipValue(depth)
	}
	switch kind {
	case acpEnvelope:
		switch key {
		case "jsonrpc":
			return d.discriminator(&d.version, 3)
		case "method":
			return d.discriminator(&d.method, 128)
		case "id":
			if d.streaming {
				return errACPFrame
			}
			d.hasID = true
		case "result", "error":
			if d.streaming {
				return errACPFrame
			}
			d.hasID = true
		case "params":
			if d.method == "" || d.method == "session/update" ||
				d.outputOnly && d.method == "session/request_permission" {
				if next, _ := d.peek(); next == '{' {
					return d.object(acpParams, depth)
				}
			}
		}
	case acpParams:
		switch key {
		case "sessionId":
			return d.discriminator(&d.session, 256)
		case "update":
			return d.object(acpUpdate, depth)
		case "toolCall":
			if d.outputOnly {
				if next, _ := d.peek(); next == '{' {
					return d.object(acpPermissionTool, depth)
				}
			}
		}
	case acpUpdate:
		switch key {
		case "title":
			if d.outputOnly {
				return d.visibleTitle(&d.titles.tool, outputTitleLimit, depth)
			}
		case "sessionUpdate":
			if err := d.discriminator(&d.update, 128); err != nil {
				return err
			}
			if d.method == "session/update" && (d.update == "agent_thought_chunk" || d.update == "plan") {
				d.discard = true
				d.releaseRecord()
			}
			if sink, ok := d.sink.(*outputSink); ok && d.outputOnly && d.update == "tool_call" {
				// A tool call begins a call also when it names its kind after its other members.
				sink.frame.start = true
			}
			return nil
		case "content":
			if next, _ := d.peek(); next == '{' {
				return d.object(acpContent, depth)
			}
		}
	case acpContent:
		switch key {
		case "type":
			return d.discriminator(&d.content, 128)
		case "text":
			switch d.update {
			case "", "agent_message_chunk":
				if d.hasID {
					return errACPFrame
				}
				if d.version == "" || d.method == "" || d.session == "" || d.update == "" || d.content == "" {
					// JSON object members can arrive in any order. Keep unclassified
					// text in the bounded record until the entire frame is validated.
					if d.recordOverflow {
						return errACPFrame
					}
					d.deferredText = len(d.record)
					return d.stringValue(nil)
				}
				if d.version != "2.0" || d.method != "session/update" || d.session != d.sessionID || d.content != "text" {
					return errACPFrame
				}
				d.streaming = true
				d.releaseRecord()
				return d.streamText()
			}
		}
	case acpPermissionTool:
		if key == "title" {
			return d.visibleTitle(&d.titles.permission, outputSubjectLimit, depth)
		}
	}
	return d.value(depth)
}

type acpVisibleTitles struct {
	tool       []byte
	permission []byte
}

func (d *acpDecoder) visibleTitle(title *[]byte, limit, depth int) error {
	next, err := d.peek()
	if err != nil {
		return err
	}
	if next != '"' {
		if *title != nil {
			d.sink.Release(cap(*title))
			*title = nil
		}
		return d.skipValue(depth)
	}
	if *title == nil {
		if err := d.sink.Acquire(d.ctx, limit); err != nil {
			return err
		}
		*title = make([]byte, 0, limit)
	}
	*title = (*title)[:0]
	size := 0
	keep := func(p []byte) {
		if remaining := limit - size; remaining > 0 {
			*title = append(*title, p[:outputPrefix(p, remaining)]...)
		}
		size = min(size+len(p), limit+1)
	}
	// The title is screened while it is read, so that the cut below sees every registered value
	// whole (issue 1755). Screening stops once the kept text runs past the limit: a value that
	// begins after that lies beyond the cut.
	var stream TextStream
	if sink, ok := d.sink.(*outputSink); ok && sink.filter.NewText != nil {
		stream = sink.filter.NewText()
	}
	var input [acpTextChunk]byte
	used := 0
	push := func() {
		if used > 0 {
			keep([]byte(stream.Push(input[:used])))
			used = 0
		}
	}
	d.skipRecording = true
	err = d.stringValue(func(p []byte) error {
		switch {
		case stream == nil:
			keep(p)
		case size <= limit:
			if len(p) > len(input)-used {
				push()
			}
			used += copy(input[used:], p)
		}
		return nil
	})
	d.skipRecording = false
	if err != nil {
		return err
	}
	if stream != nil && size <= limit {
		push()
		if size <= limit {
			keep([]byte(stream.Flush()))
		}
	}
	if size > limit {
		prefix := (*title)[:outputPrefix(*title, limit-len(outputEllipsis))]
		*title = append(bytes.TrimRight(prefix, outputEllipsis), outputEllipsis...)
	}
	return d.recordNull()
}

func (d *acpDecoder) skipValue(depth int) error {
	// Keep the surrounding record valid without copying this value.
	d.skipRecording = true
	err := d.value(depth)
	d.skipRecording = false
	if err != nil {
		return err
	}
	return d.recordNull()
}

func (d *acpDecoder) recordNull() error {
	for i := range len("null") {
		if err := d.recordByte("null"[i]); err != nil {
			return err
		}
	}
	return nil
}

func (d *acpDecoder) ignoresField(kind acpObject, key string) bool {
	if d.outputOnly {
		switch kind {
		case acpEnvelope:
			return acpField(kind, key) == 0 && (d.method == "session/update" || d.method == "session/request_permission")
		case acpParams:
			switch d.method {
			case "session/request_permission":
				return key != "sessionId" && key != "toolCall"
			case "":
				return key != "sessionId" && key != "update" && key != "toolCall"
			}
		case acpUpdate:
			if d.method == "" || d.method == "session/update" {
				if d.update == "agent_message_chunk" {
					return acpField(kind, key) == 0
				}
				switch key {
				case "sessionUpdate", "toolCallId", "title", "status":
					return false
				case "content":
					return d.update != ""
				}
				return true
			}
		case acpPermissionTool:
			return key != "title"
		}
	}
	if d.method != "session/update" || acpField(kind, key) != 0 {
		return false
	}
	switch kind {
	case acpEnvelope, acpParams:
		return true
	case acpUpdate, acpContent:
		return d.update == "agent_message_chunk"
	default:
		return false
	}
}

type acpStartReportProof struct {
	taskTitle                               string
	session, messageType, subtype, cwd      string
	serversClean, pluginsClean, skillsClean bool
	// refused holds the first entries that are not built in, for the runner's log (issue 1819).
	refused []acpRefusedEntry
}

// acpRefusedEntry is one server, plugin or skill of a start report that is not built in. An empty
// name stands for an entry without a readable name.
type acpRefusedEntry struct {
	list, name string
}

// acpRefusedEntryLimit bounds the refused entries that one start report keeps for the log.
const acpRefusedEntryLimit = 8

func (r *acpStartReportProof) refuse(list, name string) {
	if len(r.refused) < acpRefusedEntryLimit {
		r.refused = append(r.refused, acpRefusedEntry{list: list, name: name})
	}
}

func (r acpStartReportProof) clean() bool {
	return r.serversClean && r.pluginsClean && r.skillsClean
}

func (r *acpStartReportProof) read(d *acpDecoder, builtins acpBuiltins) error {
	seenSession, seenMessage := false, false
	return acpReadFields(d, 1, func(key string) (bool, error) {
		switch key {
		case "sessionId":
			if seenSession {
				return true, errACPFrame
			}
			seenSession = true
			return true, d.discriminator(&r.session, 256)
		case "message":
			if seenMessage {
				return true, errACPFrame
			}
			seenMessage = true
			return true, r.readMessage(d, builtins)
		default:
			return false, nil
		}
	})
}

func (r *acpStartReportProof) readMessage(d *acpDecoder, builtins acpBuiltins) error {
	seen := make(map[string]bool, 6)
	// The skills of a plugin wait for the list of plugins, which can come later in the message.
	var ownPlugins, pluginSkills []string
	err := acpReadFields(d, 2, func(key string) (bool, error) {
		switch key {
		case "subagent_type", "task_type":
			var name string
			err := d.toolString(&name, toolNameRead, 3)
			switch {
			case key == "task_type" && name == "local_workflow":
				// A workflow may start multiple helpers without reporting
				// any of them individually.
				r.taskTitle = "Built-in workflow started"
			case key == "task_type" && name == "local_agent", key == "subagent_type" && name != "":
				r.taskTitle = helperStartedTitle
			}
			return true, err
		case "type", "subtype", "cwd", "mcp_servers", "plugins", "skills":
			if seen[key] {
				return true, errACPFrame
			}
			seen[key] = true
		default:
			return false, nil
		}
		switch key {
		case "type":
			return true, d.discriminator(&r.messageType, 32)
		case "subtype":
			return true, d.discriminator(&r.subtype, 32)
		case "cwd":
			if next, err := d.peek(); err != nil || next != '"' {
				return false, err
			}
			var err error
			r.cwd, err = readACPReportedDirectory(d)
			return true, err
		case "mcp_servers":
			// The MCP servers a session may report are lgtm, the runner's own tool server of a
			// start that the server offers tools to, and the servers of the start's mcp.json (stage 2,
			// part 10, rule 27). Claude Code loads no other server, because session/new sets
			// strictMcpConfig and names no other server.
			clean, err := acpReadStartList(d, func() (bool, error) {
				var name string
				seenName := false
				err := acpReadFields(d, 4, func(key string) (bool, error) {
					if key != "name" {
						return false, nil
					}
					if seenName {
						return true, errACPFrame
					}
					seenName = true
					if next, err := d.peek(); err != nil || next != '"' {
						return false, err
					}
					value, err := d.boundedString(256, false)
					name = value
					return true, err
				})
				if name != toolsServerName && (name == "" || !slices.Contains(builtins.Servers, name)) {
					r.refuse("mcp_servers", name)
					return false, err
				}
				return true, err
			})
			r.serversClean = clean
			return true, err
		case "plugins":
			clean, err := acpReadStartList(d, func() (bool, error) {
				// Claude Code gives a plugin of its own program the path "builtin" and the source
				// "<name>@builtin". A plugin from a folder or a marketplace has the path of its folder.
				// The list of names counts only for a report without both.
				var name, path, source string
				seen := make(map[string]bool, 3)
				err := acpReadFields(d, 4, func(key string) (bool, error) {
					field := map[string]*string{"name": &name, "path": &path, "source": &source}[key]
					if field == nil {
						return false, nil
					}
					if seen[key] {
						return true, errACPFrame
					}
					seen[key] = true
					if next, err := d.peek(); err != nil || next != '"' {
						return false, err
					}
					value, err := d.boundedString(256, false)
					*field = value
					return true, err
				})
				builtin := path == "builtin" && source == name+"@builtin"
				if path == "" && source == "" {
					builtin = slices.Contains(builtins.Plugins, name)
				}
				if name == "" || !builtin {
					r.refuse("plugins", name)
					return false, err
				}
				ownPlugins = append(ownPlugins, name)
				return true, err
			})
			r.pluginsClean = clean
			return true, err
		case "skills":
			// The report gives only the name of a skill, and an account can turn on a skill of Claude
			// Code that no list of LGTM Studio names (issue 2621). A name without a plugin is
			// therefore accepted: the settings sources of a start leave out the skills of the
			// repository and of the owner's home, and the agent's own folder holds only managed skills.
			clean, err := acpReadStartList(d, func() (bool, error) {
				if next, err := d.peek(); err != nil || next != '"' {
					r.refuse("skills", "")
					return false, d.value(4)
				}
				name, err := d.boundedString(256, false)
				if name == "" {
					r.refuse("skills", name)
					return false, err
				}
				if strings.Contains(name, ":") && !slices.Contains(builtins.Skills, name) {
					pluginSkills = append(pluginSkills, name)
				}
				return true, err
			})
			r.skillsClean = clean
			return true, err
		}
		return false, nil
	})
	for _, name := range pluginSkills {
		plugin, _, _ := strings.Cut(name, ":")
		if !slices.Contains(ownPlugins, plugin) && !slices.Contains(ownPlugins, "cc-plugin-"+plugin) {
			r.refuse("skills", name)
			r.skillsClean = false
		}
	}
	return err
}

func acpReadStartList(d *acpDecoder, check func() (bool, error)) (bool, error) {
	if next, err := d.peek(); err != nil || next != '[' {
		return false, d.value(3)
	}
	clean := true
	err := acpReadArray(d, func() error {
		allowed, err := check()
		clean = clean && allowed
		return err
	})
	return clean, err
}

func readACPReportedDirectory(d *acpDecoder) (string, error) {
	// Use the same size limit as the reserved checkout path.
	var path [acpReportedDirectoryLimit]byte
	n := 0
	overflow := false
	err := d.stringValue(func(chunk []byte) error {
		if len(chunk) > len(path)-n {
			overflow = true
		}
		if !overflow {
			n += copy(path[n:], chunk)
		}
		return nil
	})
	if overflow || d.lossyString || err != nil {
		return "", err
	}
	return string(path[:n]), nil
}

func (d *acpDecoder) discriminator(field *string, limit int) error {
	value, err := d.boundedString(limit, true)
	*field = value
	return err
}

func (d *acpDecoder) boundedString(limit int, required bool) (string, error) {
	var buf [256]byte
	n := 0
	overflow := false
	err := d.stringValue(func(p []byte) error {
		if n+len(p) > limit {
			overflow = true
			if required {
				return errACPFrame
			}
		} else if !overflow {
			n += copy(buf[n:], p)
		}
		return nil
	})
	if overflow {
		return "", err
	}
	return string(buf[:n]), err
}

// readDiagnostic keeps only a complete bounded message so screening sees the whole secret.
func (d *acpDecoder) readDiagnostic(message *string) (bool, error) {
	next, err := d.peek()
	if err != nil || next != '"' {
		return false, err
	}
	var text strings.Builder
	overflow := false
	err = d.stringValue(func(p []byte) error {
		if text.Len()+len(p) > DiagnosticMessageLimit {
			overflow = true
		} else if !overflow {
			text.Write(p)
		}
		return nil
	})
	if err == nil && !overflow && !d.lossyString {
		*message = text.String()
	}
	return true, err
}

func (d *acpDecoder) streamText() error {
	var chunk [acpTextChunk]byte
	n := 0
	prepare := func() error {
		if sink, ok := d.sink.(interface{ prepareText(int) error }); ok {
			return sink.prepareText(len(chunk))
		}
		return nil
	}
	deliver := func() error {
		if n == 0 {
			return nil
		}
		err := d.sink.Text(chunk[:n])
		n = 0
		return err
	}
	deliverAndPrepare := func() error {
		if n == 0 {
			return nil
		}
		if err := deliver(); err != nil {
			return err
		}
		return prepare()
	}
	if err := prepare(); err != nil {
		return err
	}
	d.beforeRefill = deliverAndPrepare
	defer func() { d.beforeRefill = nil }()
	err := d.stringValue(func(p []byte) error {
		n += copy(chunk[n:], p)
		if n > len(chunk)-acpTextToken {
			return deliverAndPrepare()
		}
		return nil
	})
	// A bad suffix cannot invalidate characters already decoded.
	if flushErr := deliver(); flushErr != nil {
		return flushErr
	}
	return err
}

func (d *acpDecoder) stringValue(consume func([]byte) error) error {
	d.lossyString = false
	if err := d.expect('"'); err != nil {
		return err
	}
	for {
		b, err := d.read()
		if err != nil {
			return err
		}
		var encoded [utf8.UTFMax]byte
		var n int
		switch {
		case b == '"':
			return nil
		case b == '\\':
			character, err := d.escape()
			if err != nil {
				return err
			}
			n = utf8.EncodeRune(encoded[:], character)
		case b < 0x20:
			return errACPFrame
		case b < utf8.RuneSelf:
			encoded[0], n = b, 1
		default:
			encoded[0], n = b, 1
			for !utf8.FullRune(encoded[:n]) {
				next, err := d.peek()
				if err != nil || next&0xc0 != 0x80 {
					break
				}
				encoded[n], err = d.read()
				if err != nil {
					return err
				}
				n++
			}
			if !utf8.Valid(encoded[:n]) {
				d.lossyString = true
				if consume != nil {
					var replaced [acpTextToken]byte
					size := 0
					for range n {
						size += copy(replaced[size:], "\uFFFD")
					}
					if err := consume(replaced[:size]); err != nil {
						return err
					}
				}
				continue
			}
		}
		if consume != nil {
			if n == 1 && encoded[0] == 0 {
				d.lossyString = true
				n = utf8.EncodeRune(encoded[:], utf8.RuneError)
			}
			if err := consume(encoded[:n]); err != nil {
				return err
			}
		}
	}
}

func (d *acpDecoder) escape() (rune, error) {
	b, err := d.read()
	if err != nil {
		return 0, err
	}
	switch b {
	case '/', '"', '\\':
		return rune(b), nil
	case 'b':
		return '\b', nil
	case 'f':
		return '\f', nil
	case 'n':
		return '\n', nil
	case 'r':
		return '\r', nil
	case 't':
		return '\t', nil
	case 'u':
		first, err := d.hexRune()
		if err != nil || !utf16.IsSurrogate(first) {
			return first, err
		}
		if first >= 0xdc00 {
			d.lossyString = true
			return utf8.RuneError, nil
		}
		// Look ahead only as far as needed to distinguish a low surrogate.
		for i, match := range []string{"\\", "u", "dD", "cCdDeEfF"} {
			prefix, err := d.peekBytes(i + 1)
			if err != nil || !containsACPByte(match, prefix[i]) {
				d.lossyString = true
				return utf8.RuneError, nil
			}
		}
		if err := d.expect('\\'); err != nil {
			return 0, err
		}
		if err := d.expect('u'); err != nil {
			return 0, err
		}
		second, err := d.hexRune()
		return utf16.DecodeRune(first, second), err
	default:
		return 0, errACPFrame
	}
}

func containsACPByte(set string, b byte) bool {
	for i := range len(set) {
		if set[i] == b {
			return true
		}
	}
	return false
}

func (d *acpDecoder) hexRune() (rune, error) {
	var value rune
	for range 4 {
		b, err := d.read()
		if err != nil {
			return 0, err
		}
		value <<= 4
		switch {
		case b >= '0' && b <= '9':
			value |= rune(b - '0')
		case b|0x20 >= 'a' && b|0x20 <= 'f':
			value |= rune((b | 0x20) - 'a' + 10)
		default:
			return 0, errACPFrame
		}
	}
	return value, nil
}

func (d *acpDecoder) value(depth int) error {
	if depth >= acpMaxDepth {
		return errACPFrame
	}
	next, err := d.peek()
	if err != nil {
		return err
	}
	switch next {
	case '{':
		return d.object(acpUnclassified, depth)
	case '[':
		return d.array(depth)
	case '"':
		return d.stringValue(nil)
	case 'n':
		return d.literal("null")
	case 't':
		return d.literal("true")
	case 'f':
		return d.literal("false")
	default:
		return d.number()
	}
}

func (d *acpDecoder) array(depth int) error {
	if err := d.expect('['); err != nil {
		return err
	}
	next, err := d.space()
	if err != nil {
		return err
	}
	if next == ']' {
		return d.expect(']')
	}
	for {
		if err := d.value(depth + 1); err != nil {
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
		if _, err := d.space(); err != nil {
			return err
		}
	}
}

func (d *acpDecoder) literal(want string) error {
	for i := range len(want) {
		if err := d.expect(want[i]); err != nil {
			return err
		}
	}
	return nil
}

func (d *acpDecoder) number() error {
	next, err := d.peek()
	if err != nil {
		return err
	}
	if next == '-' {
		if err := d.expect('-'); err != nil {
			return err
		}
		next, err = d.peek()
		if err != nil {
			return err
		}
	}
	if next == '0' {
		if err := d.expect('0'); err != nil {
			return err
		}
	} else if err := d.digits(); err != nil {
		return err
	}
	if next, _ = d.peek(); next == '.' {
		if err := d.expect('.'); err != nil {
			return err
		}
		if err := d.digits(); err != nil {
			return err
		}
	}
	if next, _ = d.peek(); next == 'e' || next == 'E' {
		if err := d.expect(next); err != nil {
			return err
		}
		if next, _ = d.peek(); next == '+' || next == '-' {
			if err := d.expect(next); err != nil {
				return err
			}
		}
		return d.digits()
	}
	return nil
}

func (d *acpDecoder) digits() error {
	for count := 0; ; count++ {
		b, err := d.peek()
		if err != nil || b < '0' || b > '9' {
			if count == 0 {
				return errACPFrame
			}
			return nil
		}
		if err := d.expect(b); err != nil {
			return err
		}
	}
}
