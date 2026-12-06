package terminal

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
)

// An agent's terminal belongs to the interactive run mode (docs/specs/2026-12-03-agent-terminal-design.md,
// rules 6 and 7). The agent's keeper holds the native program of its harness under a
// pseudo-terminal, and serves that terminal here with the same record, socket and frames as an
// owner's shell. The client's Manager therefore attaches to it, resizes it and relays its bytes by
// the terminal's identifier, which the server chose in StartAgent.terminal_id. The record names the
// agent. A close of the terminal ends nothing, and the keeper ends the terminal with its program.

// agentEndedHold is how long an agent's terminal keeps the end of its program for an attachment.
const agentEndedHold = 2 * time.Second

// SubmitPause separates a line of input from the Return that submits it in Claude's editor.
const SubmitPause = 500 * time.Millisecond

// ErrAgentTerminal says that an agent's terminal could not be served.
var ErrAgentTerminal = errors.New("terminal: the agent's terminal could not be served")

// RecordsFolder returns the folder of the terminals' records in a client's state folder.
func RecordsFolder(stateDir string) string { return filepath.Join(stateDir, recordsFolder) }

// AgentOptions describe the terminal of an agent's native program.
type AgentOptions struct {
	// ID is the terminal's identifier, from StartAgent.terminal_id.
	ID string
	// Agent is the identifier of the agent.
	Agent string
	// Records is the folder of the terminals' records, RecordsFolder of the client's state folder.
	Records string
	// Master is the master side of the program's pseudo-terminal. The terminal reads the program's
	// output from it and writes input to it. The caller keeps it open until Done.
	Master *os.File
	// Folder is the agent's worktree, the terminal's starting folder.
	Folder string
	// Observe, when set, sees every piece of the program's output after the terminal kept it.
	Observe func([]byte)
	// Rules read the native program's drawn screen.
	Rules *screen.Rules
}

// AgentHost serves the terminal of an agent's native program.
type AgentHost struct {
	k    *keeper
	done chan struct{}
}

// agentTerminal is the part of a keeper that only an agent's terminal has.
type agentTerminal struct {
	id      string
	observe func([]byte)
	inputMu sync.Mutex
	// refused drops the input of every attachment, and lastInput is the time of the last input of
	// an attachment that reached the program (agent_input.go).
	refused   atomic.Bool
	lastInput atomic.Int64
	// holdMu guards hold and heldKeys: while the keeper delivers a prompt, the input of every
	// attachment waits in heldKeys, in order, and reaches the program when the hold ends
	// (agent_input.go).
	holdMu    sync.Mutex
	hold      *InputHold
	heldKeys  [][]byte
	heldBytes int

	// The keeper's mutex guards the screen and the editor acknowledgement.
	screen         *screen.Screen
	rules          *screen.Rules
	drawn          screen.Observation
	ownerPending   bool
	ownerSubmitted bool
	ownerBlank     bool
	ownerPaste     bool
	pastePrefix    int
	pasteEscapeAt  time.Time
}

// ServeAgent registers the terminal of an agent's native program and serves it until End. An
// earlier record of the same identifier, left by a keeper that ended, is replaced.
func ServeAgent(opts AgentOptions) (*AgentHost, error) {
	if !ValidID(opts.ID) || opts.Agent == "" || !filepath.IsAbs(opts.Records) || opts.Master == nil ||
		!filepath.IsAbs(opts.Folder) {
		return nil, ErrAgentTerminal
	}
	if err := os.MkdirAll(opts.Records, 0o700); err != nil {
		return nil, ErrAgentTerminal
	}
	secret := make([]byte, secretBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, ErrAgentTerminal
	}
	dir, err := os.MkdirTemp(socketBase(), socketPrefix)
	if err != nil {
		return nil, ErrAgentTerminal
	}
	cols, rows := 80, 24
	if fd, err := opts.Master.SyscallConn(); err == nil {
		_ = fd.Control(func(raw uintptr) {
			size, err := unix.IoctlGetWinsize(int(raw), unix.TIOCGWINSZ)
			if err == nil && ValidSize(uint32(size.Col), uint32(size.Row)) {
				cols, rows = int(size.Col), int(size.Row)
			}
		})
	}
	k := &keeper{
		h:      handoff{ID: opts.ID, Cwd: opts.Folder, Records: opts.Records, Secret: hex.EncodeToString(secret)},
		secret: secret, master: opts.Master, socket: filepath.Join(dir, socketName),
		agent: &agentTerminal{id: opts.Agent, observe: opts.Observe, screen: screen.New(cols, rows), rules: opts.Rules},
		ring:  NewRing(RingBytes), lastSeen: time.Now(),
		context: ShellContext{Sequence: 1, Directory: directoryLabel(opts.Folder), StartingDirectory: true},
	}
	k.cond = sync.NewCond(&k.mu)
	if k.listener, err = net.Listen("unix", k.socket); err != nil {
		removeSocket(k.socket)
		return nil, ErrAgentTerminal
	}
	data, err := json.Marshal(record{ID: opts.ID, PID: os.Getpid(), Socket: k.socket, Secret: k.h.Secret, Agent: opts.Agent})
	if err != nil {
		k.cleanup()
		return nil, ErrAgentTerminal
	}
	k.record = filepath.Join(opts.Records, opts.ID+".json")
	temporary := k.record + ".new"
	if os.WriteFile(temporary, data, 0o600) != nil || os.Rename(temporary, k.record) != nil {
		_ = os.Remove(temporary)
		k.record = ""
		k.cleanup()
		return nil, ErrAgentTerminal
	}
	h := &AgentHost{k: k, done: make(chan struct{})}
	go k.readOutput(make(chan struct{}))
	go k.accept()
	go func() {
		defer close(h.done)
		ticker := time.NewTicker(tick)
		defer ticker.Stop()
		for range ticker.C {
			if k.finished() {
				break
			}
		}
		k.cleanup()
	}()
	return h, nil
}

// input writes the bytes of an attachment or of the keeper to the program, one write at a time.
func (k *keeper) input(data []byte) {
	if k.agent == nil {
		_, _ = k.master.Write(data)
		return
	}
	a := k.agent
	if a.refused.Load() {
		return
	}
	if queued, _ := k.holdKeys(data, true); queued {
		return
	}
	for {
		a.inputMu.Lock()
		if a.refused.Load() {
			a.inputMu.Unlock()
			return
		}
		queued, wait := k.holdKeys(data, false)
		if !queued && wait == nil {
			k.flushHeldKeys()
			k.writeOwnerKeys(data)
		}
		a.inputMu.Unlock()
		if wait == nil {
			return
		}
		<-wait
	}
}

// writeOwnerKeys writes keys of an attachment to the program. The input lock is held.
func (k *keeper) writeOwnerKeys(data []byte) {
	a := k.agent
	k.mu.Lock()
	a.noteOwnerInput(data)
	split := a.rules != nil && !a.ownerPaste && batchedReturn(data)
	k.mu.Unlock()
	if split {
		last := len(data) - 1
		if _, err := k.master.Write(data[:last]); err != nil {
			return
		}
		time.Sleep(SubmitPause)
		data = data[last:]
	}
	_, _ = k.master.Write(data)
	a.lastInput.Store(time.Now().UnixNano())
}

// batchedReturn recognizes text and its final Return. Leave control key sequences
// and Returns inside bracketed pastes to the program's input decoder.
func batchedReturn(data []byte) bool {
	if len(data) < 2 || data[len(data)-1] != '\r' {
		return false
	}
	text := data[:len(data)-1]
	if bytes.HasSuffix(text, []byte(pasteEnd)) {
		return true
	}
	last, _ := utf8.DecodeLastRune(text)
	return unicode.IsPrint(last) && !bytes.ContainsRune(text, '\x1b')
}

// Write types bytes into the program, as the keeper does with a prompt. It is not interleaved with
// an attachment's input.
func (h *AgentHost) Write(data []byte) error {
	h.k.agent.inputMu.Lock()
	defer h.k.agent.inputMu.Unlock()
	return h.k.writeAgentInput(data)
}

func (k *keeper) writeAgentInput(data []byte) error {
	if _, err := k.master.Write(data); err != nil {
		return ErrDetached
	}
	return nil
}

// Resize sets the size of the program's terminal.
func (h *AgentHost) Resize(cols, rows uint16) error {
	if !ValidSize(uint32(cols), uint32(rows)) {
		return ErrSize
	}
	return h.k.resizeAgent(cols, rows)
}

// Attached says whether an attachment receives the terminal's output now.
func (h *AgentHost) Attached() bool {
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	return h.k.current != nil
}

// End records the end of the program with its exit code. An attachment receives the output that the
// terminal kept and then the end, and the terminal's record and socket are removed.
func (h *AgentHost) End(code int32) {
	h.k.mu.Lock()
	if !h.k.ended {
		h.k.ended, h.k.endedAt, h.k.code = true, time.Now(), code
		h.k.cond.Broadcast()
	}
	h.k.mu.Unlock()
}

// Done is closed once the terminal's record and socket are removed.
func (h *AgentHost) Done() <-chan struct{} { return h.done }
