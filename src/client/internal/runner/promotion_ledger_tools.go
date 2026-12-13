//go:build linux || darwin

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"unicode/utf8"
)

// Capture only the structured arguments and changes from the adapter. Text
// in the terminal, previews and tool output cannot confer file ownership.
type promotionFrame struct {
	input, content, locations []byte
	overflow                  bool
}

type promotionReader struct {
	acpByteReader
	frame *promotionFrame
	field *[]byte
}

func (r *promotionReader) ReadByte() (byte, error) {
	b, err := r.acpByteReader.ReadByte()
	if err == nil && !r.frame.overflow {
		if len(r.frame.input)+len(r.frame.content)+len(r.frame.locations) >= promotionBytesLimit {
			r.frame.overflow = true
		} else {
			*r.field = append(*r.field, b)
		}
	}
	return b, err
}

func (f *promotionFrame) capture(d *acpDecoder, key string) func() {
	var field *[]byte
	switch key {
	case "rawInput":
		field = &f.input
	case "content":
		field = &f.content
	case "locations":
		field = &f.locations
	default:
		return func() {}
	}
	previous := d.reader
	d.reader = &promotionReader{previous, f, field}
	return func() { d.reader = previous }
}

type promotionInput struct {
	Path    string  `json:"file_path"`
	Old     *string `json:"old_string"`
	New     *string `json:"new_string"`
	All     bool    `json:"replace_all"`
	Content *string `json:"content"`
}

type promotionDiff struct {
	Type string  `json:"type"`
	Path string  `json:"path"`
	Old  *string `json:"oldText"`
	New  *string `json:"newText"`
}

type promotionCall struct {
	paths   map[string]bool
	changes map[string]promotionEdit
	kind    string
	invalid bool
}

// Limit the decoded lists too. A small input can contain many empty objects.
func promotionList[T any](raw []byte) ([]T, bool) {
	if bytes.Equal(raw, []byte("null")) {
		return nil, true
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if first, err := decoder.Token(); err != nil || first != json.Delim('[') {
		return nil, false
	}
	var items []T
	for decoder.More() {
		var item T
		if len(items) == promotionEditLimit || decoder.Decode(&item) != nil {
			return nil, false
		}
		items = append(items, item)
	}
	end, err := decoder.Token()
	return items, err == nil && end == json.Delim(']') && decoder.InputOffset() == int64(len(raw))
}

func (l *promotionLedger) observe(ctx context.Context, frame toolFrame, raw promotionFrame) {
	call := l.pending[frame.id]
	if call == nil {
		if frame.kind != "edit" && frame.kind != "move" && frame.kind != "delete" && frame.diffPath == "" {
			return
		}
		if frame.id == "" || len(l.pending) >= promotionEditLimit {
			l.unknown = true
			l.persist()
			return
		}
		call = &promotionCall{paths: make(map[string]bool), changes: make(map[string]promotionEdit), kind: frame.kind}
		l.pending[frame.id] = call
		// Persist intent before checking the files. An interruption here
		// must never leave a previous ledger looking complete.
		l.persist()
	} else if frame.start {
		call.invalid = true
	}
	if raw.overflow || frame.mcp || call.kind != "edit" && call.kind != "delete" ||
		frame.kind != "" && frame.kind != call.kind || !utf8.Valid(raw.input) || !utf8.Valid(raw.content) || !utf8.Valid(raw.locations) {
		call.invalid = true
	}
	l.collect(ctx, call, raw)
	switch frame.status {
	case "failed", "cancelled", "completed":
		delete(l.pending, frame.id)
		if frame.status == "completed" {
			l.complete(call)
		}
		l.persist()
	}
}

func (l *promotionLedger) persist() {
	if l.save() != nil {
		// A stale complete record would be unsafe if a write failed.
		l.unknown = true
		_ = os.Remove(l.path)
	}
}

func (l *promotionLedger) collect(ctx context.Context, call *promotionCall, raw promotionFrame) {
	if raw.overflow {
		l.unknown = true
		return
	}
	add := func(name string) string {
		path := toolCheckoutPath(l.record.Source, name)
		if !validPromotionPath(path) || len(call.paths) >= promotionEditLimit && !call.paths[path] {
			l.unknown = true
			call.invalid = true
			return ""
		}
		for _, other := range l.pending {
			if other != call && other.paths[path] {
				other.invalid = true
				call.invalid = true
			}
		}
		call.paths[path] = true
		return path
	}
	if len(raw.locations) != 0 {
		locations, ok := promotionList[struct{ Path string }](raw.locations)
		if !ok {
			l.unknown = true
			return
		}
		for _, loc := range locations {
			add(loc.Path)
		}
	}
	if len(raw.input) != 0 {
		var input promotionInput
		if json.Unmarshal(raw.input, &input) == nil && input.Path != "" {
			path := add(input.Path)
			if input.Content != nil || input.Old != nil && input.New != nil {
				l.propose(ctx, call, path, input)
			}
		}
	}
	if len(raw.content) != 0 {
		blocks, ok := promotionList[promotionDiff](raw.content)
		if !ok {
			call.invalid = true
			return
		}
		for _, block := range blocks {
			if block.Type != "diff" {
				continue
			}
			path := add(block.Path)
			// A Claude Edit can also include a preview diff that shows
			// just the replaced fragment. Verify the tool input instead.
			if _, known := call.changes[path]; known {
				continue
			}
			if block.New == nil && call.kind != "delete" {
				call.invalid = true
				continue
			}
			if call.kind == "delete" && block.New != nil && *block.New == "" {
				block.New = nil
			}
			l.propose(ctx, call, path, promotionInput{Old: block.Old, New: block.New})
		}
	}
}

func (l *promotionLedger) propose(ctx context.Context, call *promotionCall, path string, input promotionInput) {
	if path == "" || l.record.Disputed[path] || call.invalid || l.unknown {
		return
	}
	edit, ok := l.before(ctx, path)
	if !ok {
		call.invalid = true
		return
	}
	var expected []byte
	switch {
	case input.Content != nil:
		expected = []byte(*input.Content)
	case input.Old == nil && input.New != nil && edit.AfterMode == 0:
		expected = []byte(*input.New)
	case input.Old != nil && edit.AfterMode != 0 && *input.Old == string(edit.After):
		if input.New != nil {
			expected = []byte(*input.New)
		}
	case input.Path != "" && input.Old != nil && input.New != nil && len(*input.Old) != 0 && edit.AfterMode != 0:
		old, next := []byte(*input.Old), []byte(*input.New)
		n := bytes.Count(edit.After, old)
		if n == 0 || n > 1 && !input.All || len(edit.After)+n*(len(next)-len(old)) > promotionFileLimit {
			call.invalid = true
			return
		}
		expected = bytes.ReplaceAll(edit.After, old, next)
	default:
		call.invalid = true
		return
	}
	mode := edit.AfterMode
	if input.Content == nil && input.New == nil {
		mode = 0
	} else if mode == 0 {
		mode = 0o644
	}
	if len(expected) > promotionFileLimit || !utf8.Valid(expected) {
		call.invalid = true
		return
	}
	// Some adapters publish the first frame after the write. The file
	// must be exactly the preceding image or the proposed replacement.
	data, actual, err := readPromotionFile(l.root, path, promotionFileLimit)
	if err != nil || !(actual == edit.AfterMode && bytes.Equal(data, edit.After) ||
		(actual == mode || edit.AfterMode == 0 && actual != 0) && bytes.Equal(data, expected)) {
		call.invalid = true
		return
	}
	edit.After, edit.AfterMode = expected, mode
	call.changes[path] = edit
	// Bound the pending calls together, including calls made in parallel.
	var pending []promotionEdit
	for _, other := range l.pending {
		for _, proposed := range other.changes {
			pending = append(pending, proposed)
		}
	}
	if !validPromotionEdits(pending) {
		call.invalid = true
		clear(call.changes)
	}
}

func promotionValues(changes map[string]promotionEdit) []promotionEdit {
	edits := make([]promotionEdit, 0, len(changes))
	for _, edit := range changes {
		edits = append(edits, edit)
	}
	return edits
}

func (l *promotionLedger) complete(call *promotionCall) {
	if len(call.paths) == 0 {
		l.unknown = true
	}
	for path := range call.paths {
		edit, ok := call.changes[path]
		data, mode, err := readPromotionFile(l.root, path, promotionFileLimit)
		if call.invalid || !ok || err != nil || !bytes.Equal(data, edit.After) ||
			mode != edit.AfterMode && !(edit.BeforeMode == 0 && edit.AfterMode != 0 && mode != 0 && mode&0111 == 0) {
			l.record.Disputed[path] = true
			continue
		}
		edit.AfterMode = mode
		if edit.BeforeMode == mode && bytes.Equal(edit.Before, edit.After) {
			delete(l.record.Edits, path)
		} else {
			l.record.Edits[path] = edit
		}
	}
	if !l.record.valid() {
		l.unknown = true
		clear(l.record.Disputed)
		clear(l.record.Edits)
	}
}
