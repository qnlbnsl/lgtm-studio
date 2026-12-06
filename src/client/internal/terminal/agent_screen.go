package terminal

import (
	"bytes"
	"encoding/binary"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

const ownerEditorQuiet = time.Second

var editorBackKeys = []string{"\x01", "\x02", "\x1bb", "\x1b[D", "\x1b[1;3D", "\x1b[1;5D", "\x1bOD", "\x1b[H", "\x1bOH", "\x1b[1~", "\x1b[7~"}

// keep updates the screen under the same lock as the raw output offset.
func (a *agentTerminal) keep(data []byte) {
	a.screen.Feed(data)
	previous := a.drawn
	a.drawn = a.rules.Read(a.screen)
	input := a.screen.EditorInput()
	if input.ReadSince.IsZero() || previous.State != a.drawn.State || previous.Input != a.drawn.Input || previous.Overlay != a.drawn.Overlay {
		input.ReadSince = time.Now()
	}
	if a.drawn.State != screen.Idle || a.drawn.Input != screen.Empty {
		input.EmptySince = time.Time{}
	} else if input.EmptySince.IsZero() {
		input.EmptySince = time.Now()
	}
	if a.ownerSubmitted && a.drawn.State == screen.Working {
		a.ownerPending, a.ownerSubmitted, a.ownerBlank = false, false, false
		input.PossibleSpace, input.HiddenSpace = false, false
	} else if a.drawn.Input == screen.Occupied {
		a.ownerPending, a.ownerSubmitted = false, false
		if !a.drawn.BlankDraft {
			a.ownerBlank = false
			input.PossibleSpace, input.HiddenSpace = false, false
		}
	}
}

func (a *agentTerminal) noteOwnerInput(data []byte) {
	if len(data) == 0 {
		return
	}
	input := a.screen.EditorInput()
	if !onlyReports(data) {
		input.Revision++
		if data[0] == 0x1b && (len(data) == 1 || data[1] == 0x1b) {
			input.Escape = input.Revision
		}
	}
	drawn := a.drawn
	if drawn.State == screen.Idle && drawn.Input == screen.Empty {
		a.settle(input)
		input.EmptySince = time.Now()
	}
	if drawn.Overlay || drawn.State == screen.Waiting {
		return
	}
	if bytes.IndexByte(data, ' ') >= 0 {
		// The page gathers keys into one write, so a space can follow another key.
		input.PossibleSpace = true
		for _, key := range editorBackKeys {
			if bytes.Contains(data, []byte(key)) {
				input.HiddenSpace = true
				break
			}
		}
	}
	if slices.Contains(editorBackKeys, string(data)) {
		// At the beginning of a single-space draft Claude draws the same blank cursor cell
		// as in its empty editor. A cursor move cannot clear the owner's text.
		a.ownerBlank = a.ownerBlank || a.ownerPending || drawn.BlankDraft
		input.HiddenSpace = input.HiddenSpace || input.PossibleSpace || drawn.BlankDraft
		return
	}
	switch string(data) {
	case "\x15":
		input.PossibleSpace = input.HiddenSpace
	case "\x0b":
		// Ctrl+K erases the text to the right of that cursor. The keeper's next input will
		// follow the erasure on the same pseudo-terminal.
		if !a.ownerPending && drawn.State == screen.Idle && drawn.Input == screen.Empty {
			a.ownerBlank = false
			input.PossibleSpace, input.HiddenSpace = false, false
		}
	}
	if mayAddDraft(data) {
		a.ownerPending, a.ownerSubmitted = true, false
	}
	if (a.ownerPending || a.ownerBlank) && bytes.ContainsAny(data, "\r\n") {
		a.ownerSubmitted = true
	}
}

// mayAddDraft includes paste, history and yank keys. Known erasure, submission and terminal
// responses leave the pending draft check to the screen. Ctrl+U is not such an erasure: in the
// pinned editor it erases one row of a draft of several rows, so the draft may remain.
func mayAddDraft(data []byte) bool {
	if len(data) == 1 && (data[0] == 0x1b || bytes.ContainsRune([]byte("\b\x7f\x17\x0b\r\n"), rune(data[0]))) {
		return false
	}
	return !onlyReports(data)
}

// onlyReports says whether data holds nothing but control sequences that add no text to an
// editor: mouse and focus reports, answers of the terminal, and Shift+Tab. The page gathers keys
// into one write, so every byte of data must belong to such a sequence.
func onlyReports(data []byte) bool {
	for len(data) != 0 {
		if len(data) < 3 || data[0] != 0x1b || data[1] != '[' {
			return false
		}
		end := 2
		for end < len(data) && data[end] >= 0x20 && data[end] <= 0x3f {
			end++
		}
		if end == len(data) || !bytes.ContainsRune([]byte("RcIOMmZy"), rune(data[end])) {
			return false
		}
		data = data[end+1:]
	}
	return true
}

func (h *AgentHost) Screen() screen.Observation {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	return h.k.agent.drawn
}

// SettledScreen returns the drawn state and whether it was read twice at least screen.Settle
// apart with no other state between.
func (h *AgentHost) SettledScreen() (screen.Observation, bool) {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	a := h.k.agent
	return a.drawn, a.screen.EditorInput().Settled(time.Now())
}

// OwnerInput reports the revision of the editor's input and the revision of the owner's latest
// Escape. An owner key, a prompt typed by the keeper and an erasure by the keeper each advance
// the revision, so a record of an earlier revision matches no later content of the editor.
func (h *AgentHost) OwnerInput() (revision, escape uint64) {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	input := h.k.agent.screen.EditorInput()
	return input.Revision, input.Escape
}

// EmptyInput reports an idle editor that has drawn the owner's last edit, on two readings at
// least screen.Settle apart.
func (h *AgentHost) EmptyInput() bool {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	return h.k.agent.emptyEditor(false)
}

// emptyEditor reports an empty editor that has drawn the owner's last edit, on two readings at
// least screen.Settle apart. The editor is idle, or also working when working is true. The
// keeper's mutex is held.
func (a *agentTerminal) emptyEditor(working bool) bool {
	if a.drawn.Input != screen.Empty || a.drawn.State != screen.Idle && (!working || a.drawn.State != screen.Working) {
		return false
	}
	input := a.screen.EditorInput()
	now := time.Now()
	if !input.Settled(now) || a.drawn.State == screen.Idle && (input.EmptySince.IsZero() || now.Sub(input.EmptySince) < screen.Settle) {
		return false
	}
	if a.drawn.State == screen.Idle {
		a.settle(input)
	}
	return !a.ownerPending && !a.ownerBlank && !input.HiddenSpace
}

// settle ends the wait for keys that left the drawn editor idle and empty for the quiet time.
// A space that a cursor key hid stays, because the program draws it like an empty editor.
func (a *agentTerminal) settle(input *screen.EditorInput) {
	if !input.EmptySince.IsZero() && time.Since(input.EmptySince) >= ownerEditorQuiet {
		a.ownerPending, a.ownerBlank, a.ownerSubmitted = false, false, false
		input.PossibleSpace = input.HiddenSpace
	}
}

// ClearRestoredInput erases a verified keeper prompt with the cursor at its end.
// Owner input and the next screen are checked while holding the same lock used to submit text.
func (h *AgentHost) ClearRestoredInput(expected string, revision uint64) bool {
	k, a := h.k, h.k.agent
	a.inputMu.Lock()
	defer a.inputMu.Unlock()
	k.mu.Lock()
	defer k.mu.Unlock()
	if a.drawn.State != screen.Idle || a.screen.EditorInput().Revision != revision || !matchesRestoredInput(a.drawn.EditorText, expected) {
		return false
	}
	erase := byte(0x15)
	if strings.ContainsRune(a.drawn.EditorText, '\n') {
		// Ctrl+U in the pinned editor erases one line. A single Ctrl+C clears its draft.
		erase = 0x03
	}
	if err := k.writeAgentInput([]byte{erase}); err != nil {
		return false
	}
	// A second Ctrl+C would close the program, so one record erases once.
	a.forget()
	return true
}

// forget says that the keeper changed the editor: the drawn state counts again only after the
// program drew it anew. The keeper's mutex is held.
func (a *agentTerminal) forget() {
	input := a.screen.EditorInput()
	input.Revision++
	input.ReadSince = time.Time{}
	a.drawn = screen.Observation{}
}

// DiscardDraft discards a draft of the editor with one Ctrl+C, which the pinned program reads as
// the erasure of a draft of any number of rows, or as an interrupt of a working turn that keeps the
// draft. It presses the key only when the editor, idle or working, was read twice and holds a draft:
// one that the screen shows, or a space of the owner that a cursor key hid at the start of an
// editor that the program draws as empty. A second Ctrl+C while the program shows "Press Ctrl-C
// again to exit" would end the program without its SessionEnd hook, so the caller presses it again
// only after the editor was read anew. It reports whether the key was written.
func (h *AgentHost) DiscardDraft() bool {
	k, a := h.k, h.k.agent
	a.inputMu.Lock()
	defer a.inputMu.Unlock()
	k.mu.Lock()
	defer k.mu.Unlock()
	input := a.screen.EditorInput()
	drawn := a.drawn
	if drawn.Overlay || drawn.State != screen.Idle && drawn.State != screen.Working || !input.Settled(time.Now()) {
		return false
	}
	hidden := drawn.State == screen.Idle && drawn.Input == screen.Empty && (a.ownerBlank || input.HiddenSpace)
	if drawn.Input != screen.Occupied && !hidden {
		return false
	}
	if err := k.writeAgentInput([]byte{0x03}); err != nil {
		return false
	}
	a.ownerPending, a.ownerBlank, a.ownerSubmitted = false, false, false
	input.PossibleSpace, input.HiddenSpace = false, false
	a.forget()
	return true
}

// SubmitCommandIfEmpty types a command of the program, which the keeper sends on purpose, into an
// empty editor and submits it. Unlike SubmitIfEmpty, the editor may also belong to a working turn:
// the pinned program takes /exit during a turn and ends.
func (h *AgentHost) SubmitCommandIfEmpty(data []byte, allowed func() bool, beforeReturn func() error) (bool, error) {
	attempted, _, err := h.submit(func(int) []byte { return data }, true, allowed, beforeReturn, 0)
	return attempted, err
}

// ErrOwnerTyped says that the owner's input changed while the keeper typed, so the keeper did not
// press Return.
var ErrOwnerTyped = errors.New("the owner's input changed while the keeper typed")

// pastedPlaceholder is what the pinned editor draws for a prompt of four or more lines, or for a long
// line written at once, such as "[Pasted text #1 +3 lines]" or "[Pasted text #2]".
var pastedPlaceholder = regexp.MustCompile(`^\[Pasted text #[0-9]+(?: \+[0-9]+ lines)?\]$`)

// pastedLimit is a length of a prompt of one line from which the pinned program may draw it as a
// placeholder: a line of 700 characters was drawn as its text, and one of 900 as a placeholder.
const pastedLimit = 800

func matchesRestoredInput(drawn, expected string) bool {
	if drawn == "" || expected == "" {
		return false
	}
	if pastedPlaceholder.MatchString(drawn) {
		return strings.Count(expected, "\n") >= 3 || utf8.RuneCountInString(expected) >= pastedLimit
	}
	for {
		line, rest, continued := strings.Cut(drawn, "\n")
		tail, matches := strings.CutPrefix(expected, line)
		if !matches || !continued {
			return matches && tail == ""
		}
		// An explicit newline stays in the prompt. A wrap can consume one word separator.
		next, _, _ := strings.Cut(rest, "\n")
		if strings.HasPrefix(tail, "\n") || strings.HasPrefix(tail, " ") && !strings.HasPrefix(tail, next) {
			tail = tail[1:]
		}
		drawn, expected = rest, tail
	}
}

// SubmitIfEmpty serializes a checked prompt and its return with the owner's keys. data returns
// the bytes to type for the screen's rows, which the program's handling of a paste depends on. The
// callback may hold the return until the corresponding dispatch receipt has been recorded. The
// Return follows only when the owner's input did not change since the typing began.
//
// The keeper takes turns with the owner: from the moment it decides to type, the owner's keys wait
// (InputHold) until the caller releases the returned hold, or until holdLimit passes. The hold is
// returned whenever the typing was attempted, also with an error, so that the caller ends it after
// it has erased an abandoned paste. A delivery waits while an earlier hold lasts.
func (h *AgentHost) SubmitIfEmpty(data func(rows int) []byte, allowed func() bool, beforeReturn func() error, holdLimit time.Duration) (bool, *InputHold, error) {
	return h.submit(data, false, allowed, beforeReturn, holdLimit)
}

func (h *AgentHost) submit(data func(rows int) []byte, working bool, allowed func() bool, beforeReturn func() error, holdLimit time.Duration) (bool, *InputHold, error) {
	k, a := h.k, h.k.agent
	a.inputMu.Lock()
	defer a.inputMu.Unlock()
	// Keys that an ended hold kept back reach the program before the editor is read.
	k.flushHeldKeys(false)
	k.mu.Lock()
	empty := a.emptyEditor(working)
	rows := a.screen.Rows()
	k.mu.Unlock()
	if !empty || !allowed() {
		return false, nil, nil
	}
	var hold *InputHold
	if holdLimit > 0 {
		if hold = k.beginHold(holdLimit); hold == nil {
			return false, nil, nil
		}
	}
	if err := k.writeAgentInput(data(rows)); err != nil {
		return true, hold, err
	}
	// The same text typed again is not the restored prompt of an earlier cancelled turn.
	k.mu.Lock()
	a.screen.EditorInput().Revision++
	typed := a.screen.EditorInput().Revision
	k.mu.Unlock()
	if err := beforeReturn(); err != nil {
		return true, hold, err
	}
	k.mu.Lock()
	changed := a.screen.EditorInput().Revision != typed
	k.mu.Unlock()
	if changed {
		return true, hold, ErrOwnerTyped
	}
	return true, hold, k.writeAgentInput([]byte("\r"))
}

// resizeAgent sets the size of the program's terminal. It waits for a prompt that the keeper is
// typing, whose form the program decides by the rows that it had when the typing began.
func (k *keeper) resizeAgent(cols, rows uint16) error {
	fd, err := k.master.SyscallConn()
	if err != nil {
		return ErrDetached
	}
	k.agent.inputMu.Lock()
	defer k.agent.inputMu.Unlock()
	k.mu.Lock()
	defer k.mu.Unlock()
	var resizeErr error
	if err := fd.Control(func(raw uintptr) {
		resizeErr = unix.IoctlSetWinsize(int(raw), unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows})
	}); err != nil {
		return err
	}
	if resizeErr == nil && k.agent.screen.Resize(int(cols), int(rows)) {
		k.agent.drawn = screen.Observation{}
		k.agent.screen.EditorInput().EmptySince = time.Time{}
		k.agent.screen.EditorInput().ReadSince = time.Time{}
	}
	return resizeErr
}

func (a *attached) replay(offset uint64, data []byte) error {
	for len(data) != 0 {
		n := min(ChunkBytes, len(data))
		if err := a.write(frameOutput, append(binary.BigEndian.AppendUint64(nil, offset), data[:n]...)); err != nil {
			return err
		}
		offset += uint64(n)
		data = data[n:]
	}
	return nil
}
