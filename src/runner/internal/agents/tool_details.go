package agents

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

// The tool details of link revision 4: a kind, a preview and the whole output.
const (
	toolPreviewLimit = 2048
	toolPlaceLimit   = 512
	toolOutputLimit  = 1 << 20
	toolCommandLines = 8
	toolEditLines    = 12
	toolOtherLines   = 8
	// A place is read with room for one more character, so that a longer
	// place is shortened with an ellipsis when it is shown.
	toolPlaceRead = toolPlaceLimit + utf8.UTFMax
	toolPathRead  = 1024
	toolKindRead  = 32
	// toolNameRead bounds the server and the tool of an MCP call. A longer name is cut, and a cut
	// name never equals a name that the runner approves.
	toolNameRead = 64
	// A change is held while it is read, so that its unified diff can name
	// the lines of each side. A longer change is sent line by line.
	toolDiffHold = 8 << 10
	// The charge of a running call's preview: the place, the collected
	// lines and the bookkeeping of the preview.
	toolPreviewCharge = toolPlaceLimit + toolPreviewLimit + 64
)

// errToolHold says that a change cannot be held. The change is then sent
// line by line, so the error never ends the agent.
var errToolHold = errors.New("The tool output has no room to hold a change.")

// toolFilePlace introduces a screened checkout path on the first line of an edit preview.
const toolFilePlace = "File: "

func toolCheckoutPath(root, path string) string {
	if path == "" || !utf8.ValidString(path) || strings.ContainsFunc(path, func(r rune) bool {
		return !unicode.IsPrint(r) || r == '\\'
	}) {
		return ""
	}
	for element := range strings.SplitSeq(path, "/") {
		if element == ".." {
			return ""
		}
	}
	if filepath.IsAbs(path) {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return ""
		}
		path = relative
	} else {
		path = strings.TrimPrefix(path, "./")
	}
	if checkout.ValidPath(path) != nil {
		return ""
	}
	return path
}

// toolKindOf maps the kind of an Agent Client Protocol (ACP) tool call.
func toolKindOf(kind string) linkv1.ToolKind {
	switch kind {
	case "":
		return linkv1.ToolKind_TOOL_KIND_UNSPECIFIED
	case "read":
		return linkv1.ToolKind_TOOL_KIND_READ
	case "edit":
		return linkv1.ToolKind_TOOL_KIND_EDIT
	case "delete":
		return linkv1.ToolKind_TOOL_KIND_DELETE
	case "move":
		return linkv1.ToolKind_TOOL_KIND_MOVE
	case "search":
		return linkv1.ToolKind_TOOL_KIND_SEARCH
	case "execute":
		return linkv1.ToolKind_TOOL_KIND_EXECUTE
	case "think":
		return linkv1.ToolKind_TOOL_KIND_THINK
	case "fetch":
		return linkv1.ToolKind_TOOL_KIND_FETCH
	default:
		return linkv1.ToolKind_TOOL_KIND_OTHER
	}
}

// toolDetails are the details of one tool frame that its revision carries.
type toolDetails struct {
	helper, helperStarted bool
	kind                  linkv1.ToolKind
	path                  string
	query                 string
	command               string
	// text says that the frame carries output, so the call needs a preview.
	text, omitted bool
}

// place returns the first line of the preview that this frame names: the
// command line of a command, the path of a change, and the place or the query
// of anything else. It is empty when the frame names none, and the preview
// then keeps the place of an earlier frame.
func (d *toolDetails) place(kind linkv1.ToolKind) string {
	switch kind {
	case linkv1.ToolKind_TOOL_KIND_EXECUTE:
		return d.command
	case linkv1.ToolKind_TOOL_KIND_EDIT:
		return d.path
	}
	for _, place := range []string{d.path, d.query, d.command} {
		if place != "" {
			return place
		}
	}
	return ""
}

// toolFrame collects the details of the tool frame being decoded.
type toolFrame struct {
	helper, helperStarted     bool
	seen                      bool
	id, status, kind          string
	location, input, diffPath string
	query, command            string
	// chunk says that the frame carries a piece of a command's output on the terminal channel.
	// Such a piece continues a call and never begins one.
	chunk   bool
	omitted bool
	// start says that the frame is a tool_call, which begins a call. mcp is the pinned Codex
	// adapter's mark _meta.is_mcp_tool_call, and server and tool are the call's rawInput.server and
	// rawInput.tool. Together they name a call of an MCP tool, which codexCalls remembers.
	start, mcp   bool
	server, tool string
	// serverCut and toolCut say that the server's or the tool's name was longer than toolNameRead
	// and was cut, so that it is not the whole subject of a request. Issue 1904.
	serverCut, toolCut bool
}

func (f *toolFrame) details() *toolDetails {
	if !f.seen {
		return nil
	}
	details := &toolDetails{helper: f.helper, helperStarted: f.helperStarted, kind: toolKindOf(f.kind), query: f.query, command: f.command, omitted: f.omitted}
	for _, path := range []string{f.diffPath, f.location, f.input} {
		if path != "" {
			details.path = path
			break
		}
	}
	return details
}

// toolBegin names the tool call whose output the next pieces of text carry.
type toolBegin struct {
	id       string
	update   bool
	status   string
	title    string
	hasTitle bool
	details  toolDetails
}

func (f *toolFrame) begin(d *acpDecoder) *toolBegin {
	begin := &toolBegin{id: f.id, update: d.update == "tool_call_update" || f.chunk, status: f.status}
	if details := f.details(); details != nil {
		begin.details = *details
	}
	begin.details.text = true
	if d.titles.tool != nil {
		begin.title, begin.hasTitle = string(d.titles.tool), true
	}
	return begin
}

// toolDetail reads a field of a tool update that carries its kind, its place
// or its output. It reports false for a field that the decoder reads itself.
// The output fields stay out of the frame's record, which keeps its cap.
func (d *acpDecoder) toolDetail(key string, depth int) (bool, error) {
	sink, ok := d.sink.(*outputSink)
	if !ok || !d.outputOnly || d.method != "session/update" || d.session == "" || d.session != d.sessionID {
		return false, nil
	}
	frame := &sink.frame
	if d.update != "tool_call" && d.update != "tool_call_update" {
		// The pinned Claude Code adapter writes _meta and toolCallId before sessionUpdate. The
		// identifier is kept for the rest of the frame, which the record resets, so that output
		// of a tool update that names itself later reaches its call.
		if d.update != "" {
			return false, nil
		}
		switch key {
		case "_meta":
			return true, d.toolMeta(frame, sink, depth)
		case "toolCallId":
			if next, err := d.peek(); err != nil || next != '"' {
				return err != nil, err
			}
			value, err := d.boundedString(256, false)
			frame.id = value
			return true, err
		case "status", "kind", "rawInput", "locations", "rawOutput":
			// Only a tool update has these members, so they are read the same way before the
			// update names its kind (issue 1742).
		case "content":
			// A message chunk's content is one block. Only a tool update's content is a list.
			if next, err := d.peek(); err != nil || next != '[' {
				return err != nil, err
			}
		default:
			return false, nil
		}
	} else if d.update == "tool_call" {
		frame.start = true
	}
	next, err := d.peek()
	if err != nil {
		return true, err
	}
	switch key {
	case "toolCallId", "status":
		// The record keeps both fields. They are read here as well, because
		// the output of the call can arrive before the record is complete.
		if next != '"' {
			return false, nil
		}
		value, err := d.boundedString(256, false)
		if key == "toolCallId" {
			frame.id = value
		} else {
			frame.status = value
		}
		frame.seen = true
		return true, err
	case "_meta":
		return true, d.toolMeta(frame, sink, depth)
	case "kind", "rawInput", "locations", "content", "rawOutput":
	default:
		return false, nil
	}
	frame.seen = true
	text := toolText{d: d, sink: sink}
	if sink.promotion != nil {
		defer d.promotion.capture(d, key)()
	}
	d.skipRecording = true
	switch key {
	case "kind":
		err = d.toolString(&frame.kind, toolKindRead, depth)
	case "rawInput":
		err = d.toolInput(frame, depth)
	case "locations":
		err = d.toolLocations(frame, depth)
	case "content":
		err = d.toolContent(&text, frame, depth)
	case "rawOutput":
		err = d.toolRawOutput(&text, depth)
	}
	if err == nil {
		err = text.end()
	}
	d.beforeRefill = nil
	d.skipRecording = false
	if err != nil {
		return true, err
	}
	return true, d.recordNull()
}

// toolMeta reads the terminal channel in the _meta of a tool update, and the pinned Codex
// adapter's mark of an MCP tool call, is_mcp_tool_call. The runner declares
// _meta.terminal_output_delta, so both pinned adapters send a command's output there as pieces
// that are appended in order: Codex 2.12.1 streams them, and Claude Code 0.113.0 sends the whole
// output in one piece. A piece under terminal_output is read the same way. The adapters name the
// call in terminal_id. Claude Code writes _meta before toolCallId and terminal_id before data,
// so terminal_id names the call when no toolCallId came before it. Every other key is skipped.
func (d *acpDecoder) toolMeta(frame *toolFrame, sink *outputSink, depth int) error {
	d.skipRecording = true
	err := acpReadFields(d, depth, func(key string) (bool, error) {
		if key == "claudeCode" {
			return true, acpReadFields(d, depth+1, func(field string) (bool, error) {
				if field != "toolName" {
					return false, nil
				}
				var name string
				err := d.toolString(&name, toolNameRead, depth+2)
				frame.helper = slices.Contains(claudeHelperTools(), name)
				return true, err
			})
		}
		if key == "is_mcp_tool_call" {
			// The only JSON value that begins with t is true.
			next, err := d.peek()
			if err != nil {
				return true, err
			}
			frame.mcp = next == 't'
			return true, d.value(depth + 1)
		}
		if key != "terminal_output_delta" && key != "terminal_output" {
			return false, nil
		}
		text := toolText{d: d, sink: sink, joined: true}
		err := acpReadFields(d, depth+1, func(key string) (bool, error) {
			switch key {
			case "terminal_id":
				if frame.id != "" {
					return false, nil
				}
				if next, err := d.peek(); err != nil || next != '"' {
					return false, err
				}
				value, err := d.boundedString(256, false)
				frame.id = value
				return true, err
			case "data":
				if frame.id == "" {
					// A piece that names no call cannot reach one.
					return false, nil
				}
				frame.chunk = true
				return true, text.stringField(depth + 2)
			}
			return false, nil
		})
		if err == nil {
			err = text.end()
		}
		d.beforeRefill = nil
		return true, err
	})
	d.skipRecording = false
	if err != nil {
		return err
	}
	return d.recordNull()
}

// toolString reads a string up to the limit and skips any other value.
func (d *acpDecoder) toolString(value *string, limit, depth int) error {
	return d.toolStringCut(value, nil, limit, depth)
}

// toolStringCut reads a string like toolString, and sets cut when it was longer than the limit.
func (d *acpDecoder) toolStringCut(value *string, cut *bool, limit, depth int) error {
	next, err := d.peek()
	if err != nil {
		return err
	}
	if next != '"' {
		return d.value(depth)
	}
	var read []byte
	shortened := false
	err = d.stringValue(func(p []byte) error {
		n := 0
		if room := limit - len(read); room > 0 {
			n = outputPrefix(p, room)
			read = append(read, p[:n]...)
		}
		shortened = shortened || n < len(p)
		return nil
	})
	*value = string(read)
	if cut != nil {
		*cut = shortened
	}
	return err
}

func (d *acpDecoder) toolInput(frame *toolFrame, depth int) error {
	return acpReadFields(d, depth, func(key string) (bool, error) {
		switch key {
		case "receiverThreadIds":
			if next, err := d.peek(); err != nil || next != '[' {
				return false, err
			}
			return true, acpReadArray(d, func() error {
				var child string
				err := d.toolString(&child, 256, depth+2)
				frame.helperStarted = frame.helperStarted || child != ""
				return err
			})
		case "activityKind":
			var activity string
			err := d.toolString(&activity, toolNameRead, depth+1)
			frame.helperStarted = activity == "started"
			return true, err
		case "command", "cmd":
			return true, d.toolCommand(&frame.command, depth+1)
		case "file_path", "filePath", "path", "Path", "notebook_path":
			return true, d.toolString(&frame.input, toolPlaceRead, depth+1)
		case "pattern", "query", "url":
			return true, d.toolString(&frame.query, toolPlaceRead, depth+1)
		case "server":
			return true, d.toolStringCut(&frame.server, &frame.serverCut, toolNameRead, depth+1)
		case "tool":
			return true, d.toolStringCut(&frame.tool, &frame.toolCut, toolNameRead, depth+1)
		}
		return false, nil
	})
}

// toolCommand reads a command line, or the words of a command joined by spaces.
func (d *acpDecoder) toolCommand(command *string, depth int) error {
	next, err := d.peek()
	if err != nil || next != '[' {
		if err != nil {
			return err
		}
		return d.toolString(command, toolPlaceRead, depth)
	}
	var line strings.Builder
	return acpReadArray(d, func() error {
		var word string
		if err := d.toolString(&word, toolPlaceRead, depth+1); err != nil {
			return err
		}
		if word != "" && line.Len() < toolPlaceRead {
			if line.Len() != 0 {
				line.WriteByte(' ')
			}
			line.WriteString(word[:outputPrefix([]byte(word), toolPlaceRead-line.Len())])
			*command = line.String()
		}
		return nil
	})
}

func (d *acpDecoder) toolLocations(frame *toolFrame, depth int) error {
	if next, err := d.peek(); err != nil || next != '[' {
		if err != nil {
			return err
		}
		return d.value(depth)
	}
	first := true
	return acpReadArray(d, func() error {
		if !first {
			return d.value(depth + 1)
		}
		first = false
		return acpReadFields(d, depth+1, func(key string) (bool, error) {
			if key != "path" {
				return false, nil
			}
			return true, d.toolString(&frame.location, toolPlaceRead, depth+2)
		})
	})
}

// toolContent sends the text and the changes of an ACP content list.
func (d *acpDecoder) toolContent(text *toolText, frame *toolFrame, depth int) error {
	if next, err := d.peek(); err != nil || next != '[' {
		if err != nil {
			return err
		}
		return d.value(depth)
	}
	return acpReadArray(d, func() error { return d.toolBlock(text, frame, depth+1) })
}

func (d *acpDecoder) toolBlock(text *toolText, frame *toolFrame, depth int) error {
	var kind string
	change := toolDiff{text: text}
	defer change.release()
	err := acpReadFields(d, depth, func(key string) (bool, error) {
		switch key {
		case "type":
			return true, d.toolString(&kind, toolKindRead, depth+1)
		case "content":
			return true, d.toolBlockText(text, depth+1)
		case "path":
			return true, d.toolString(&change.path, toolPathRead, depth+1)
		case "oldText", "newText":
			if kind != "" && kind != "diff" {
				return false, nil
			}
			return true, change.read(key == "newText", depth+1)
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if change.active || kind == "diff" {
		frame.diffPath = change.path
	}
	return change.finish()
}

// toolBlockText sends the text of a content block. Other content is skipped.
func (d *acpDecoder) toolBlockText(text *toolText, depth int) error {
	var kind string
	return acpReadFields(d, depth, func(key string) (bool, error) {
		switch key {
		case "type":
			return true, d.toolString(&kind, toolKindRead, depth+1)
		case "text":
			if kind != "" && kind != "text" {
				return false, nil
			}
			return true, text.stringField(depth + 1)
		}
		return false, nil
	})
}

// toolRawOutput sends a raw output that is a text, a list of text blocks, or
// an object with the text of a command.
func (d *acpDecoder) toolRawOutput(text *toolText, depth int) error {
	next, err := d.peek()
	if err != nil {
		return err
	}
	switch next {
	case '"':
		return text.stringField(depth)
	case '[':
		return acpReadArray(d, func() error {
			return acpReadFields(d, depth+1, func(key string) (bool, error) {
				if key != "text" {
					return false, nil
				}
				return true, text.stringField(depth + 2)
			})
		})
	case '{':
		return acpReadFields(d, depth, func(key string) (bool, error) {
			switch key {
			case "metadata":
				var parent, child string
				err := acpReadFields(d, depth+1, func(field string) (bool, error) {
					switch field {
					case "parentSessionId":
						return true, d.toolString(&parent, 256, depth+2)
					case "sessionId":
						return true, d.toolString(&child, 256, depth+2)
					}
					return false, nil
				})
				text.sink.frame.helperStarted = parent != "" && parent == d.sessionID && child != "" && child != parent
				return true, err
			case "stdout", "stderr", "output", "text":
				return true, text.stringField(depth + 1)
			}
			return false, nil
		})
	}
	return d.value(depth)
}

// toolText sends the whole output of one field of a tool frame to the sender
// in chunks, after the sender has room for each chunk.
type toolText struct {
	d     *acpDecoder
	sink  *outputSink
	chunk [acpTextChunk]byte
	n     int
	open  bool
	wrote bool
	last  byte
	// prefix starts every line of a change that is sent line by line.
	prefix    byte
	lineStart bool
	// hunks, when set, gives every prefixed line a hunk header of its own.
	hunks *toolHunks
	// joined says that the next frame continues the text, as the pieces of the terminal channel
	// do, so the text ends without a newline of its own.
	joined bool
}

// toolHunks numbers the one-line hunks of a change that is sent line by line. The runner cannot
// hold such a change, so it cannot count the lines of a larger hunk before its lines. A hunk of
// one line keeps the change a valid unified diff: each old line is removed where it stands, and
// each new line is added after the lines that came before it.
type toolHunks struct{ old, new uint64 }

func (h *toolHunks) header(prefix byte) []byte {
	oldCount, newCount := ",0 +", ",1 @@\n"
	if prefix == '-' {
		h.old++
		oldCount, newCount = ",1 +", ",0 @@\n"
	} else {
		h.new++
	}
	line := strconv.AppendUint([]byte("@@ -"), h.old, 10)
	line = strconv.AppendUint(append(line, oldCount...), h.new, 10)
	return append(line, newCount...)
}

func (w *toolText) start() error {
	if w.open {
		return nil
	}
	if w.d.heldTool != nil {
		w.open = true
		return nil
	}
	// When the body precedes the call's identity or update kind, it could
	// be a late result of another turn. Only an already bound item can
	// receive such output immediately. Terminal deltas are always updates.
	frame := &w.sink.frame
	if w.d.outputOnly && (frame.id == "" || w.d.update == "" && !frame.chunk && w.sink.toolItem(frame.id) == nil) {
		w.open = true
		return w.sink.request(outputRequest{kind: outputToolHold, held: &w.d.heldTool})
	}
	if err := w.sink.request(outputRequest{kind: outputToolBegin, begin: w.sink.frame.begin(w.d)}); err != nil {
		return err
	}
	w.open = true
	if err := w.sink.request(outputRequest{kind: outputPrepareToolText, size: len(w.chunk)}); err != nil {
		return err
	}
	w.d.beforeRefill = w.deliverAndPrepare
	return nil
}

func (w *toolText) deliver() error {
	if w.n == 0 {
		return nil
	}
	if held := w.d.heldTool; held != nil {
		// Never screen a partial credential as a complete output. If the
		// buffer fills, omit this body with a diagnostic.
		if len(held)+w.n > cap(held) {
			w.sink.frame.omitted = true
		} else if !w.sink.frame.omitted {
			w.d.heldTool = append(held, w.chunk[:w.n]...)
		}
		w.n = 0
		return nil
	}
	err := w.sink.request(outputRequest{kind: outputToolText, bytes: w.chunk[:w.n], size: w.n})
	w.n = 0
	return err
}

func (w *toolText) deliverAndPrepare() error {
	if w.n == 0 {
		return nil
	}
	if err := w.deliver(); err != nil {
		return err
	}
	if w.d.heldTool != nil {
		return nil
	}
	return w.sink.request(outputRequest{kind: outputPrepareToolText, size: len(w.chunk)})
}

// put writes bytes without a line prefix.
func (w *toolText) put(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	if err := w.start(); err != nil {
		return err
	}
	w.wrote, w.last = true, p[len(p)-1]
	for len(p) > 0 {
		k := copy(w.chunk[w.n:], p)
		w.n += k
		p = p[k:]
		if w.n == len(w.chunk) {
			if err := w.deliverAndPrepare(); err != nil {
				return err
			}
		}
	}
	return nil
}

// text writes bytes and starts each line with the prefix, when one is set.
func (w *toolText) text(p []byte) error {
	if w.prefix == 0 {
		return w.put(p)
	}
	for len(p) > 0 {
		if w.lineStart {
			if w.hunks != nil {
				if err := w.put(w.hunks.header(w.prefix)); err != nil {
					return err
				}
			}
			if err := w.put([]byte{w.prefix}); err != nil {
				return err
			}
			w.lineStart = false
		}
		line := p
		if i := bytes.IndexByte(p, '\n'); i >= 0 {
			line, w.lineStart = p[:i+1], true
		}
		if err := w.put(line); err != nil {
			return err
		}
		p = p[len(line):]
	}
	return nil
}

// separate ends the last line, so that the next block starts on its own line.
func (w *toolText) separate() error {
	if w.wrote && w.last != '\n' {
		return w.put([]byte{'\n'})
	}
	return nil
}

// stringField sends a string value as a block of its own and skips any other value.
func (w *toolText) stringField(depth int) error {
	next, err := w.d.peek()
	if err != nil {
		return err
	}
	if next != '"' {
		return w.d.value(depth)
	}
	if err := w.separate(); err != nil {
		return err
	}
	return w.d.stringValue(w.text)
}

// end delivers the last chunk and asks the sender to send everything.
func (w *toolText) end() error {
	if !w.open {
		return nil
	}
	w.prefix = 0
	if !w.joined {
		if err := w.separate(); err != nil {
			return err
		}
	}
	if err := w.deliver(); err != nil {
		return err
	}
	w.d.beforeRefill = nil
	w.open = false
	if w.d.heldTool != nil {
		return nil
	}
	return w.sink.request(outputRequest{kind: outputToolEnd})
}

// toolDiff turns the old and the new text of an ACP diff into a unified diff.
// A change that fits the hold is sent as one hunk with three lines of context.
// A longer change, or one without room to hold it, is sent line by line:
// its header, every old line after a minus and every new line after a plus.
type toolDiff struct {
	text      *toolText
	active    bool
	path      string
	hasOld    bool
	hold      []byte
	oldLen    int
	reserved  int
	streaming bool
	header    bool
	stage     byte
	hunks     toolHunks
}

func (f *toolDiff) read(newer bool, depth int) error {
	d := f.text.d
	next, err := d.peek()
	if err != nil {
		return err
	}
	if next != '"' {
		// A null old text names a new file.
		return d.value(depth)
	}
	if !f.active {
		f.active = true
		if err := f.reserve(); err != nil {
			return err
		}
	}
	prefix := byte('-')
	if newer {
		prefix = '+'
	} else {
		f.hasOld = true
	}
	if err := f.enter(prefix); err != nil {
		return err
	}
	return d.stringValue(f.add)
}

func (f *toolDiff) reserve() error {
	err := f.text.sink.request(outputRequest{kind: outputTryReserve, size: toolDiffHold})
	switch {
	case err == nil:
		f.reserved = toolDiffHold
		f.hold = make([]byte, 0, toolDiffHold)
		return nil
	case errors.Is(err, errToolHold):
		f.streaming = true
		return nil
	}
	return err
}

func (f *toolDiff) release() {
	if f.reserved != 0 {
		f.hold = nil
		f.text.sink.Release(f.reserved)
		f.reserved = 0
	}
}

// enter starts the old or the new side of the change.
func (f *toolDiff) enter(prefix byte) error {
	if !f.streaming {
		switch {
		case f.stage == '+' && prefix == '-':
			// An old text after the new one is sent in the order it came.
			if err := f.spill(); err != nil {
				return err
			}
		case prefix == '+' && f.stage != '+':
			f.oldLen = len(f.hold)
			f.stage = prefix
			return nil
		default:
			f.stage = prefix
			return nil
		}
	}
	if err := f.writeHeader(); err != nil {
		return err
	}
	if f.stage != prefix {
		w := f.text
		if err := f.endSide(); err != nil {
			return err
		}
		w.prefix, w.lineStart = prefix, true
	}
	f.stage = prefix
	return nil
}

// endSide ends the old or the new side of a change sent line by line. A side whose last line has
// no newline gets the marker of a unified diff.
func (f *toolDiff) endSide() error {
	w := f.text
	w.prefix = 0
	if w.wrote && w.last != '\n' {
		return w.put([]byte("\n\\ No newline at end of file\n"))
	}
	return nil
}

func (f *toolDiff) add(p []byte) error {
	if !f.streaming {
		if len(f.hold)+len(p) <= cap(f.hold) {
			f.hold = append(f.hold, p...)
			return nil
		}
		if err := f.spill(); err != nil {
			return err
		}
	}
	return f.text.text(p)
}

// spill sends the held part of the change line by line and continues so.
func (f *toolDiff) spill() error {
	f.streaming = true
	old, newer := f.hold, []byte(nil)
	if f.stage == '+' {
		old, newer = f.hold[:f.oldLen], f.hold[f.oldLen:]
	}
	w := f.text
	if err := f.writeHeader(); err != nil {
		return err
	}
	if len(old) != 0 {
		w.prefix, w.lineStart = '-', true
		if err := w.text(old); err != nil {
			return err
		}
	}
	if f.stage == '+' {
		if err := f.endSide(); err != nil {
			return err
		}
		w.prefix, w.lineStart = '+', true
		if err := w.text(newer); err != nil {
			return err
		}
	} else {
		w.prefix, w.lineStart = '-', len(old) == 0 || old[len(old)-1] == '\n'
	}
	f.hold = f.hold[:0]
	return nil
}

func (f *toolDiff) writeHeader() error {
	if f.header {
		return nil
	}
	f.header = true
	w := f.text
	w.prefix = 0
	if err := w.separate(); err != nil {
		return err
	}
	// writeHeader runs only for a change sent line by line.
	w.hunks = &f.hunks
	return w.put([]byte(toolDiffHeader(f.displayPath(), f.hasOld)))
}

func (f *toolDiff) displayPath() string {
	if root := f.text.sink.checkoutPath; root != "" {
		return cmp.Or(toolCheckoutPath(root, f.path), "(path unavailable)")
	}
	return f.path
}

func toolDiffHeader(path string, hasOld bool) string {
	old := path
	if !hasOld {
		old = "/dev/null"
	}
	return "--- " + old + "\n+++ " + path + "\n"
}

func (f *toolDiff) finish() error {
	if !f.active {
		return nil
	}
	w := f.text
	if f.streaming {
		err := f.endSide()
		w.hunks = nil
		return err
	}
	old, newer := f.hold, []byte(nil)
	if f.stage == '+' {
		old, newer = f.hold[:f.oldLen], f.hold[f.oldLen:]
	}
	return writeUnifiedDiff(w, f.displayPath(), f.hasOld, old, newer)
}

// writeUnifiedDiff writes one hunk that replaces the lines between the common
// first and last lines of both sides, with up to three lines of context.
func writeUnifiedDiff(w *toolText, path string, hasOld bool, old, newer []byte) error {
	pa, pb, common := 0, 0, 0
	for pa < len(old) && pb < len(newer) {
		ea, eb := diffLineEnd(old, pa), diffLineEnd(newer, pb)
		if !bytes.Equal(old[pa:ea], newer[pb:eb]) {
			break
		}
		pa, pb, common = ea, eb, common+1
	}
	sa, sb := len(old), len(newer)
	for sa > pa && sb > pb {
		ba, bb := diffLineStart(old, pa, sa), diffLineStart(newer, pb, sb)
		if !bytes.Equal(old[ba:sa], newer[bb:sb]) {
			break
		}
		sa, sb = ba, bb
	}
	if pa == sa && pb == sb {
		return nil
	}
	before := pa
	for range 3 {
		if before > 0 {
			before = diffLineStart(old, 0, before)
		}
	}
	after := sa
	for range 3 {
		if after < len(old) {
			after = diffLineEnd(old, after)
		}
	}
	context := diffLines(old[before:pa])
	oldCount := context + diffLines(old[pa:sa]) + diffLines(old[sa:after])
	newCount := context + diffLines(newer[pb:sb]) + diffLines(old[sa:after])
	oldStart, newStart := common-context+1, common-context+1
	if oldCount == 0 {
		oldStart--
	}
	if newCount == 0 {
		newStart--
	}
	w.prefix = 0
	if err := w.separate(); err != nil {
		return err
	}
	hunk := toolDiffHeader(path, hasOld) + "@@ -" + strconv.Itoa(oldStart) + "," + strconv.Itoa(oldCount) +
		" +" + strconv.Itoa(newStart) + "," + strconv.Itoa(newCount) + " @@\n"
	if err := w.put([]byte(hunk)); err != nil {
		return err
	}
	for _, part := range []struct {
		prefix byte
		lines  []byte
	}{{' ', old[before:pa]}, {'-', old[pa:sa]}, {'+', newer[pb:sb]}, {' ', old[sa:after]}} {
		if err := writeDiffLines(w, part.prefix, part.lines); err != nil {
			return err
		}
	}
	return nil
}

func writeDiffLines(w *toolText, prefix byte, text []byte) error {
	for start := 0; start < len(text); {
		end := diffLineEnd(text, start)
		if err := w.put([]byte{prefix}); err != nil {
			return err
		}
		if err := w.put(text[start:end]); err != nil {
			return err
		}
		if text[end-1] != '\n' {
			if err := w.put([]byte("\n\\ No newline at end of file\n")); err != nil {
				return err
			}
		}
		start = end
	}
	return nil
}

// diffLineEnd returns the end of the line that starts at start, after its newline.
func diffLineEnd(text []byte, start int) int {
	if i := bytes.IndexByte(text[start:], '\n'); i >= 0 {
		return start + i + 1
	}
	return len(text)
}

// diffLineStart returns the start of the line that ends at end, not before floor.
func diffLineStart(text []byte, floor, end int) int {
	if i := bytes.LastIndexByte(text[floor:end-1], '\n'); i >= 0 {
		return floor + i + 1
	}
	return floor
}

func diffLines(text []byte) int {
	lines := bytes.Count(text, []byte{'\n'})
	if len(text) != 0 && text[len(text)-1] != '\n' {
		lines++
	}
	return lines
}

// toolPreview collects the preview of a running tool call from its filtered output.
type toolPreview struct {
	place string
	body  []byte
	tail  bool
	set   bool
}

// feed adds filtered output. A command keeps the end of its output. Any
// other kind keeps the start.
func (p *toolPreview) feed(kind linkv1.ToolKind, text string) {
	if !p.set {
		p.set, p.tail = true, kind == linkv1.ToolKind_TOOL_KIND_EXECUTE
		p.body = make([]byte, 0, toolPreviewLimit)
	}
	if !p.tail {
		n := min(toolPreviewLimit-len(p.body), len(text))
		for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
			n--
		}
		p.body = append(p.body, text[:n]...)
		return
	}
	if len(text) >= toolPreviewLimit {
		p.body = append(p.body[:0], text[len(text)-toolPreviewLimit:]...)
	} else {
		if drop := len(p.body) + len(text) - toolPreviewLimit; drop > 0 {
			p.body = p.body[:copy(p.body, p.body[drop:])]
		}
		p.body = append(p.body, text...)
	}
	// Keep whole characters after the front was dropped.
	start := 0
	for start < len(p.body) && !utf8.RuneStart(p.body[start]) {
		start++
	}
	if start != 0 {
		p.body = p.body[:copy(p.body, p.body[start:])]
	}
}

// render returns the preview of a revision: the place, then the lines of the output.
func (p *toolPreview) render(kind linkv1.ToolKind) string {
	if p == nil {
		return ""
	}
	var body string
	switch {
	case p.tail:
		body = lastPreviewLines(string(p.body), toolCommandLines)
	case kind == linkv1.ToolKind_TOOL_KIND_EDIT:
		body = firstPreviewLines(string(p.body), toolEditLines, true)
	default:
		body = firstPreviewLines(string(p.body), toolOtherLines, false)
	}
	preview := p.place
	if body == "" {
		return preview
	}
	if preview != "" {
		preview += "\n"
	} else if kind == linkv1.ToolKind_TOOL_KIND_EDIT && strings.HasPrefix(body, toolFilePlace) {
		// The first line of raw output cannot stand in for a path supplied by the adapter.
		preview = "\n"
	}
	if room := toolPreviewLimit - len(preview); len(body) > room && p.tail {
		// A command keeps the end of its output after its command line.
		cut := len(body) - max(room, 0)
		for cut < len(body) && !utf8.RuneStart(body[cut]) {
			cut++
		}
		body = body[cut:]
	}
	preview += body
	return preview[:outputPrefix([]byte(preview), toolPreviewLimit)]
}

// firstPreviewLines skips an opening code fence, and the file names of a
// change, and returns the first lines that follow.
func firstPreviewLines(text string, count int, change bool) string {
	for {
		line, rest, found := strings.Cut(text, "\n")
		if !found || !strings.HasPrefix(line, "```") &&
			!(change && (strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ "))) {
			break
		}
		text = rest
	}
	end := 0
	for range count {
		i := strings.IndexByte(text[end:], '\n')
		if i < 0 {
			return text
		}
		end += i + 1
	}
	return strings.TrimSuffix(text[:end], "\n")
}

// lastPreviewLines drops a closing code fence and returns the last lines.
func lastPreviewLines(text string, count int) string {
	text = strings.TrimRight(text, "\n")
	if i := strings.LastIndexByte(text, '\n'); i >= 0 && strings.HasPrefix(text[i+1:], "```") {
		text = strings.TrimRight(text[:i], "\n")
	} else if i < 0 && strings.HasPrefix(text, "```") {
		return ""
	}
	start := len(text)
	for range count {
		i := strings.LastIndexByte(text[:start], '\n')
		if i < 0 {
			return text
		}
		start = i
	}
	return text[start+1:]
}

// toolStream is the whole output of the tool call that the current frame
// writes. It holds the filtered pieces that wait to be sent.
type toolStream struct {
	active  bool
	key     [sha256.Size]byte
	kind    linkv1.ToolKind
	discard bool
	bind    *visibleOutput
	raw     []byte
	spill   string
	final   bool
	full    bool
}

func (t *toolStream) idle() bool { return !t.active }

func (t *toolStream) drained() bool { return t.bind == nil && len(t.raw) == 0 && t.spill == "" }

// urgent says that the stream must be sent before the sender waits for its timer.
func (t *toolStream) urgent() bool {
	return t.active && (t.bind != nil || t.final && !t.drained() || t.full || len(t.raw) >= maxOutputPiece)
}

// beginTool selects the tool call of the following pieces. A call that is not
// known yet gets its first revision before any piece, so the item is bound.
func (s *outputSender) beginTool(begin *toolBegin) {
	s.tool = toolStream{active: true, discard: true}
	if begin == nil || begin.id == "" || s.opts.Filter.SafeKey != nil && !s.opts.Filter.SafeKey(begin.id) {
		return
	}
	key := sha256.Sum256([]byte(begin.id))
	entry, exists := s.tools[key]
	kind := begin.details.kind
	switch {
	case exists && !entry.terminal && !entry.cut:
		if kind == linkv1.ToolKind_TOOL_KIND_UNSPECIFIED {
			kind = entry.kind
		}
		if entry.preview == nil && s.reservePreview() {
			entry.preview = &toolPreview{}
			s.tools[key] = entry
		}
	case !exists && !begin.update:
		bind := &visibleOutput{toolKey: key, status: toolBindStatus(begin.status), details: &begin.details}
		if begin.hasTitle {
			bind.title, bind.hasTitle = strings.ReplaceAll(begin.title, "\x00", "�"), true
		}
		s.tool.bind = bind
	default:
		return
	}
	if kind == linkv1.ToolKind_TOOL_KIND_UNSPECIFIED {
		kind = linkv1.ToolKind_TOOL_KIND_OTHER
	}
	s.tool.key, s.tool.kind, s.tool.discard = key, kind, false
}

// toolBindStatus is the status of the revision that binds a new item. A frame
// that already ends the call binds it as running and ends it with its record.
func toolBindStatus(status string) linkv1.ToolStatus {
	switch value := outputToolStatus(status); value {
	case linkv1.ToolStatus_TOOL_STATUS_PENDING, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS:
		return value
	case linkv1.ToolStatus_TOOL_STATUS_UNSPECIFIED:
		return linkv1.ToolStatus_TOOL_STATUS_PENDING
	}
	return linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS
}

func (s *outputSender) reservePreview() bool {
	return toolPreviewCharge+acpPermissionRoom <= maxPendingOutput-s.credit && s.reserve(toolPreviewCharge)
}

// toolDetailsFor returns the kind and the preview of a revision. It returns
// the charge of a preview that it created for this revision.
func (s *outputSender) toolDetailsFor(current *toolOutput, details *toolDetails, title string) (linkv1.ToolKind, *toolPreview, int) {
	kind, preview, charge := current.kind, current.preview, 0
	if details != nil && details.kind != linkv1.ToolKind_TOOL_KIND_UNSPECIFIED {
		kind = details.kind
	}
	if kind == linkv1.ToolKind_TOOL_KIND_UNSPECIFIED {
		kind = linkv1.ToolKind_TOOL_KIND_OTHER
	}
	if details == nil || current.terminal {
		return kind, preview, 0
	}
	place := details.place(kind)
	// A command without a command line shows its title, until a frame names the command line.
	fallback := ""
	if kind == linkv1.ToolKind_TOOL_KIND_EXECUTE && (preview == nil || preview.place == "") {
		fallback = title
	}
	if preview == nil && (place != "" || fallback != "" || details.text) && s.reservePreview() {
		preview, charge = &toolPreview{}, toolPreviewCharge
	}
	if preview != nil {
		if place = cmp.Or(place, fallback); place != "" {
			if kind == linkv1.ToolKind_TOOL_KIND_EDIT && s.opts.checkoutPath != "" {
				preview.place = ""
				path := toolCheckoutPath(s.opts.checkoutPath, place)
				label := toolFilePlace + path
				if path != "" && len(label) <= toolPlaceLimit && s.display(label, toolPlaceLimit) == label {
					preview.place = label
				}
			} else {
				preview.place = s.shortDisplay(place, toolPlaceLimit)
			}
		}
	}
	return kind, preview, charge
}

func (s *outputSender) acceptToolText(request outputRequest) bool {
	t := &s.tool
	if !t.active || t.discard {
		return true
	}
	if !s.growBuffer(&t.raw, request.size) {
		t.full = true
		return false
	}
	t.full = false
	if request.kind == outputToolText {
		t.raw = append(t.raw, request.bytes...)
	}
	return true
}

func (s *outputSender) tryReserve(size int) error {
	if size <= 0 || size+outputRecordRoom+2*acpTextChunk > maxPendingOutput-s.credit {
		return errToolHold
	}
	s.reserve(size)
	return nil
}

// sendToolStream sends the binding revision of a new call, then its pieces.
func (s *outputSender) sendToolStream() (bool, error) {
	t := &s.tool
	if t.bind != nil {
		progress, refused, err := s.toolRevision(t.bind)
		if err != nil || !progress {
			return progress, err
		}
		t.bind = nil
		if refused {
			t.discard = true
			s.dropToolText()
		}
		s.finishToolStream()
		return true, nil
	}
	if len(t.raw) == 0 && t.spill == "" {
		return false, nil
	}
	if t.discard {
		s.dropToolText()
		s.finishToolStream()
		return true, nil
	}
	if !t.final && !s.closed && !t.full && !s.flush && len(t.raw) < maxOutputPiece {
		return false, nil
	}
	return s.sendToolText()
}

func (s *outputSender) sendToolText() (bool, error) {
	t := &s.tool
	entry := s.tools[t.key]
	final := t.final || s.closed
	limit := min(maxOutputPiece, toolOutputLimit-entry.bytes)
	var text, rest string
	var consumed int
	if limit > 0 {
		var err error
		text, consumed, rest, err = s.screenText(t.raw, t.spill, final, limit)
		if err != nil || s.paused {
			return false, err
		}
	}
	if text == "" {
		if limit == 0 || limit < utf8.UTFMax && final {
			s.cutTool(entry)
			return true, nil
		}
		return false, nil
	}
	fingerprint := sha256.Sum256([]byte(text))
	if s.rejected == fingerprint {
		return false, errOutputSend
	}
	event := s.outputEvent(entry.item, linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT)
	event.GetThreadOutput().Part = &linkv1.ThreadOutput_ToolOutput{ToolOutput: &linkv1.OutputToolOutput{
		Position: uint32(entry.bytes), Text: text,
	}}
	committed, err := s.emit(event)
	if errors.Is(err, ErrStaleOutputScreening) {
		s.rejected = fingerprint
		return true, nil
	}
	if err != nil || !committed {
		return false, err
	}
	s.rejected = [sha256.Size]byte{}
	entry.bytes += len(text)
	if entry.preview != nil {
		entry.preview.feed(t.kind, text)
	}
	s.tools[t.key] = entry
	t.spill = rest
	copy(t.raw, t.raw[consumed:])
	clear(t.raw[len(t.raw)-consumed:])
	t.raw = t.raw[:len(t.raw)-consumed]
	if len(t.raw) == 0 {
		capacity := cap(t.raw)
		t.raw = nil
		s.release(capacity)
	}
	if entry.bytes == toolOutputLimit && !t.drained() {
		s.cutTool(entry)
	}
	s.finishToolStream()
	return true, nil
}

// cutTool drops the rest of an output that is longer than its limit.
func (s *outputSender) cutTool(entry toolOutput) {
	entry.cut = true
	s.tools[s.tool.key] = entry
	s.tool.discard = true
	s.dropToolText()
	s.finishToolStream()
}

func (s *outputSender) dropToolText() {
	t := &s.tool
	if capacity := cap(t.raw); capacity != 0 {
		t.raw = nil
		s.release(capacity)
	}
	t.spill = ""
}

// finishToolStream ends the stream once its last piece was sent.
func (s *outputSender) finishToolStream() {
	t := &s.tool
	if t.active && t.final && t.drained() {
		s.dropToolText()
		s.tool = toolStream{}
	}
}
