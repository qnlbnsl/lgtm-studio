package terminal

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

// keep updates the screen under the same lock as the raw output offset.
func (a *agentTerminal) keep(data []byte) {
	a.screen.Feed(data)
	a.drawn = a.rules.Read(a.screen)
	if a.ownerSubmitted && a.drawn.State == screen.Working {
		a.ownerPending, a.ownerSubmitted, a.ownerBlank = false, false, false
	} else if a.drawn.Input == screen.Occupied {
		a.ownerPending, a.ownerSubmitted = false, false
		if !a.drawn.BlankDraft {
			a.ownerBlank = false
		}
	}
}

func (a *agentTerminal) noteOwnerInput(data []byte) {
	drawn := a.drawn
	if drawn.Overlay || drawn.State == screen.Waiting {
		return
	}
	switch string(data) {
	case "\x01", "\x02", "\x1bb", "\x1b[D", "\x1b[1;3D", "\x1b[1;5D", "\x1bOD", "\x1b[H", "\x1bOH", "\x1b[1~", "\x1b[7~":
		// At the beginning of a single-space draft Claude draws the same blank cursor cell
		// as in its empty editor. A cursor move cannot clear the owner's text.
		a.ownerBlank = a.ownerBlank || a.ownerPending || drawn.BlankDraft
		return
	case "\x0b":
		// Ctrl+K erases the text to the right of that cursor. The keeper's next input will
		// follow the erasure on the same pseudo-terminal.
		if !a.ownerPending && drawn.State == screen.Idle && drawn.Input == screen.Empty {
			a.ownerBlank = false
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

// EmptyInput reports an idle editor that has drawn the owner's last edit.
func (h *AgentHost) EmptyInput() bool {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	a := h.k.agent
	return !a.ownerPending && !a.ownerBlank && a.drawn.State == screen.Idle && a.drawn.Input == screen.Empty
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
