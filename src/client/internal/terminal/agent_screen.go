package terminal

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

const ownerEditorQuiet = time.Second

var editorBackKeys = []string{"\x01", "\x02", "\x1bb", "\x1b[D", "\x1b[1;3D", "\x1b[1;5D", "\x1bOD", "\x1b[H", "\x1bOH", "\x1b[1~", "\x1b[7~"}

// keep updates the screen under the same lock as the raw output offset.
func (a *agentTerminal) keep(data []byte) {
	a.screen.Feed(data)
	a.drawn = a.rules.Read(a.screen)
	input := a.screen.EditorInput()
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
// responses leave the pending draft check to the screen.
func mayAddDraft(data []byte) bool {
	if len(data) == 1 && (data[0] == 0x1b || bytes.ContainsRune([]byte("\b\x7f\x15\x17\x0b\r\n"), rune(data[0]))) {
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

// OwnerInput reports the revision of the editor's input and the revision of the owner's latest
// Escape. An owner key, a prompt typed by the keeper and an erasure by the keeper each advance
// the revision, so a record of an earlier revision matches no later content of the editor.
func (h *AgentHost) OwnerInput() (revision, escape uint64) {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	input := h.k.agent.screen.EditorInput()
	return input.Revision, input.Escape
}

// EmptyInput reports an idle editor that has drawn the owner's last edit.
func (h *AgentHost) EmptyInput() bool {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	a := h.k.agent
	if a.drawn.State != screen.Idle || a.drawn.Input != screen.Empty {
		return false
	}
	input := a.screen.EditorInput()
	a.settle(input)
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
	a.screen.EditorInput().Revision++
	a.drawn = screen.Observation{}
	return true
}

func matchesRestoredInput(drawn, expected string) bool {
	if drawn == "" || expected == "" {
		return false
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

// SubmitIfEmpty serializes a checked prompt and its return with the owner's keys. The callback
// may hold the return until the corresponding dispatch receipt has been recorded.
func (h *AgentHost) SubmitIfEmpty(data []byte, allowed func() bool, beforeReturn func() error) (bool, error) {
	k, a := h.k, h.k.agent
	a.inputMu.Lock()
	defer a.inputMu.Unlock()
	if !h.EmptyInput() || !allowed() {
		return false, nil
	}
	if err := k.writeAgentInput(data); err != nil {
		return true, err
	}
	// The same text typed again is not the restored prompt of an earlier cancelled turn.
	k.mu.Lock()
	a.screen.EditorInput().Revision++
	k.mu.Unlock()
	if err := beforeReturn(); err != nil {
		return true, err
	}
	return true, k.writeAgentInput([]byte("\r"))
}

func (k *keeper) resizeAgent(cols, rows uint16) error {
	fd, err := k.master.SyscallConn()
	if err != nil {
		return ErrDetached
	}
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
