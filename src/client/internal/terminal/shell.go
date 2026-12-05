// Package terminal runs the owner's shells of a machine (part 9 of stage 2, sprint C, in
// docs/specs/2026-12-02-rest-of-the-website-design.md, "Terminals").
//
// Each shell runs under a pseudo-terminal in a keeper: a process of the client program, started
// with the role terminal-keeper, which leads a session of its own and so outlives the client. The
// keeper keeps the last 64 KiB of output in memory, and serves the client on a socket in a private
// folder. A record in the client's state folder names the keeper, its socket and its secret, and
// never a byte of the terminal. A restarted client finds every keeper again through these records.
package terminal

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// The rules of a terminal.
const (
	// MaxTerminals is the most terminals that a machine runs.
	MaxTerminals = 8
	// KeeperRole is the argument with which the client program runs as the keeper of one shell.
	KeeperRole = "terminal-keeper"
	// The sizes of a terminal.
	MinCols, MaxCols = 10, 500
	MinRows, MaxRows = 5, 300
	// ChunkBytes is the most output of one Event, the chunk of the service stream.
	ChunkBytes = 32768
	// maxIDBytes is the longest identifier of a terminal.
	maxIDBytes = 64
)

// The waits of a keeper and of its client.
const (
	// defaultClientWait is how long a keeper keeps its shell without any client, as the keeper of
	// an agent does.
	defaultClientWait = time.Hour
	// endedHold is how long a keeper keeps the end of its shell for a client that is not attached,
	// as a terminal lives 5 minutes after the last page left it.
	endedHold = 5 * time.Minute
	// hangupGrace is how long a shell has after a hangup before it is killed.
	hangupGrace = 2 * time.Second
	// drainLimit is how long the keeper reads output after its shell ended.
	drainLimit = 500 * time.Millisecond
	readyLimit = 15 * time.Second
	dialLimit  = 5 * time.Second
	helloLimit = 10 * time.Second
	tick       = 200 * time.Millisecond
)

// The files of the keepers.
const (
	recordsFolder = "terminals"
	socketPrefix  = "lgtm-term-"
	socketName    = "s"
	secretBytes   = 32
	handoffLimit  = 1 << 20
	frameLimit    = ChunkBytes + 64
	keeperReady   = 'k'
)

// The frames between a client and a keeper: a type byte, a big-endian length of 4 bytes, and the
// payload.
const (
	frameHello    = 'h' // mode, secret, offset
	frameAttached = 'a' // oldest, next
	frameOutput   = 'o' // offset, bytes
	frameExit     = 'x' // exit code
	frameContext  = 'm' // latest screened shell context
	frameTaken    = 't' // nothing: a newer attachment took the terminal
	frameInput    = 'i' // bytes
	frameResize   = 'r' // columns, rows
	frameClose    = 'c' // nothing
	framePing     = 'p' // nothing
	frameDone     = 'd' // nothing
	modeAttach    = 'a'
	modeControl   = 'c'
)

// Errors of the terminals.
var (
	// ErrNotFound says that the machine does not hold the terminal.
	ErrNotFound = errors.New("terminal: the machine does not hold this terminal")
	// ErrLimit says that the machine runs MaxTerminals terminals.
	ErrLimit = errors.New("terminal: the machine runs 8 terminals")
	// ErrSize says that a size is outside 10 to 500 columns and 5 to 300 rows.
	ErrSize = errors.New("terminal: the size is not valid")
	// ErrID says that an identifier is not 1 to 64 lowercase letters, digits or hyphens.
	ErrID = errors.New("terminal: the identifier is not valid")
	// ErrFolder says that the folder of a terminal is not an absolute folder.
	ErrFolder = errors.New("terminal: the folder is not valid")
	// ErrStart says that the keeper or its shell could not start.
	ErrStart = errors.New("terminal: the shell could not start")
	// ErrDetached says that the attachment ended: it was closed, or the keeper is gone.
	ErrDetached = errors.New("terminal: the attachment ended")
	// ErrTaken says that a newer attachment took the terminal.
	ErrTaken = errors.New("terminal: a newer attachment took the terminal")
)

// ValidSize says whether a size is one of a terminal.
func ValidSize(cols, rows uint32) bool {
	return cols >= MinCols && cols <= MaxCols && rows >= MinRows && rows <= MaxRows
}

// ValidID says whether an identifier can name a terminal and its record.
func ValidID(id string) bool {
	if id == "" || len(id) > maxIDBytes {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// ShellEnv returns the environment of a shell: the client's own, without the variables whose names
// start with LGTM_, with TERM=xterm-256color and COLORTERM=truecolor.
func ShellEnv(env []string) []string {
	out := make([]string, 0, len(env)+2)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "LGTM_") || name == "TERM" || name == "COLORTERM" {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
}

// shellPath is the shell named by SHELL, or /bin/sh.
func shellPath(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], "SHELL="); ok && filepath.IsAbs(value) {
			return value
		}
	}
	return "/bin/sh"
}

// record names a keeper. It is the file <id>.json of the folder terminals of the state folder.
type record struct {
	ID     string `json:"id"`
	PID    int    `json:"pid"`
	Socket string `json:"socket"`
	Secret string `json:"secret"`
	// Agent names the agent whose interactive keeper holds the terminal (agent.go). An agent's
	// terminal does not count against MaxTerminals, and a close of it ends nothing.
	Agent string `json:"agent,omitempty"`
}

// handoff is what the client gives a new keeper on its standard input.
type handoff struct {
	ID         string        `json:"id"`
	Cwd        string        `json:"cwd"`
	Shell      string        `json:"shell"`
	Env        []string      `json:"env"`
	Cols       uint16        `json:"cols"`
	Rows       uint16        `json:"rows"`
	Records    string        `json:"records"`
	SocketBase string        `json:"socket_base"`
	Secret     string        `json:"secret"`
	ClientWait time.Duration `json:"client_wait"`
}

// Options configure a Manager.
type Options struct {
	// StateDir is the client's state folder. The records of the keepers live in its folder
	// terminals.
	StateDir string
	// Helper is the client program, which runs the keepers. Empty uses the running program.
	Helper string
	// Env is the client's environment. Nil uses the environment of the process.
	Env []string
	// ClientWait is how long a keeper keeps its shell without any client. Zero means one hour.
	ClientWait time.Duration
}

// Manager starts the keepers of a machine's shells and attaches to them. Its state is the folder of
// records, so a restarted client holds the same terminals.
type Manager struct {
	opts Options
	mu   sync.Mutex
}

// NewManager returns a Manager.
func NewManager(opts Options) *Manager {
	if opts.ClientWait <= 0 {
		opts.ClientWait = defaultClientWait
	}
	return &Manager{opts: opts}
}

func (m *Manager) folder() string { return filepath.Join(m.opts.StateDir, recordsFolder) }

// Recover forgets the records of keepers that ended while no client ran, and returns how many
// terminals the machine still holds. A client calls it at its start.
func (m *Manager) Recover() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.records())
}

// records returns the records of the living keepers, and removes the others with their sockets.
func (m *Manager) records() map[string]record {
	held := make(map[string]record)
	entries, err := os.ReadDir(m.folder())
	if err != nil {
		return held
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !ValidID(id) {
			continue
		}
		path := filepath.Join(m.folder(), entry.Name())
		rec, err := readRecord(path)
		if err != nil || rec.ID != id || !alive(rec.PID) {
			_ = os.Remove(path)
			if err == nil {
				removeSocket(rec.Socket)
			}
			continue
		}
		held[id] = rec
	}
	return held
}

func readRecord(path string) (record, error) {
	var rec record
	data, err := os.ReadFile(path)
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, err
	}
	if rec.PID <= 0 || !validSocket(rec.Socket) {
		return rec, ErrNotFound
	}
	return rec, nil
}

// alive says whether a process runs.
func alive(pid int) bool {
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

// validSocket accepts only the socket of a keeper's own folder.
func validSocket(path string) bool {
	return filepath.IsAbs(path) && filepath.Base(path) == socketName &&
		strings.HasPrefix(filepath.Base(filepath.Dir(path)), socketPrefix)
}

func removeSocket(path string) {
	if !validSocket(path) {
		return
	}
	_ = os.Remove(path)
	dir := filepath.Dir(path)
	for _, file := range []string{"bashrc", ".zshenv", ".zprofile", ".zshrc", ".zlogin"} {
		_ = os.Remove(filepath.Join(dir, file))
	}
	_ = os.Remove(dir)
}

// socketBase is the folder of the keepers' socket folders: the user's runtime folder when there is
// one, and the temporary folder otherwise. A socket's path must stay short.
func socketBase() string {
	if base := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(base) {
		if info, err := os.Stat(base); err == nil && info.IsDir() {
			return base
		}
	}
	return os.TempDir()
}

// Count returns how many terminals the machine holds.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.records())
}

// ownerTerminals counts the owner's terminals among the held records. An agent's terminal belongs
// to its agent's limit, not to the owner's.
func ownerTerminals(held map[string]record) int {
	count := 0
	for _, rec := range held {
		if rec.Agent == "" {
			count++
		}
	}
	return count
}

// Open starts a shell in folder and attaches to it from its first byte. An identifier that the
// machine already holds attaches to that terminal, so that a repeated open starts no second shell.
func (m *Manager) Open(ctx context.Context, id, folder string, cols, rows uint32) (*Attachment, error) {
	if !ValidID(id) {
		return nil, ErrID
	}
	if !ValidSize(cols, rows) {
		return nil, ErrSize
	}
	if !filepath.IsAbs(folder) {
		return nil, ErrFolder
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return nil, ErrFolder
	}
	m.mu.Lock()
	held := m.records()
	rec, ok := held[id]
	if !ok {
		if ownerTerminals(held) >= MaxTerminals {
			m.mu.Unlock()
			return nil, ErrLimit
		}
		var err error
		rec, err = m.spawn(ctx, id, folder, uint16(cols), uint16(rows))
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
	}
	m.mu.Unlock()
	return m.attach(ctx, rec, 0)
}

// spawn starts the keeper of a new shell and waits until its record is written.
func (m *Manager) spawn(ctx context.Context, id, folder string, cols, rows uint16) (record, error) {
	helper := m.opts.Helper
	if helper == "" {
		var err error
		if helper, err = os.Executable(); err != nil {
			return record{}, ErrStart
		}
	}
	env := m.opts.Env
	if env == nil {
		env = os.Environ()
	}
	if err := os.MkdirAll(m.folder(), 0o700); err != nil {
		return record{}, ErrStart
	}
	secret := make([]byte, secretBytes)
	if _, err := rand.Read(secret); err != nil {
		return record{}, ErrStart
	}
	data, err := json.Marshal(handoff{
		ID: id, Cwd: folder, Shell: shellPath(env), Env: ShellEnv(env), Cols: cols, Rows: rows,
		Records: m.folder(), SocketBase: socketBase(), Secret: hex.EncodeToString(secret), ClientWait: m.opts.ClientWait,
	})
	if err != nil || len(data) > handoffLimit {
		return record{}, ErrStart
	}
	cmd := exec.Command(helper, KeeperRole)
	cmd.Env = env
	cmd.Dir = "/"
	// The keeper leads a session of its own, so that neither the client's end nor a signal to the
	// client's process group reaches it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return record{}, ErrStart
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return record{}, ErrStart
	}
	if err := cmd.Start(); err != nil {
		return record{}, ErrStart
	}
	go func() { _ = cmd.Wait() }()
	_, err = stdin.Write(data)
	_ = stdin.Close()
	ready := make(chan byte, 1)
	go func() {
		one := make([]byte, 1)
		if n, _ := io.ReadFull(stdout, one); n == 1 {
			ready <- one[0]
		}
		close(ready)
	}()
	timer := time.NewTimer(readyLimit)
	defer timer.Stop()
	var got byte
	select {
	case got = <-ready:
	case <-timer.C:
	case <-ctx.Done():
	}
	if err != nil || got != keeperReady {
		_ = cmd.Process.Kill()
		return record{}, ErrStart
	}
	rec, err := readRecord(filepath.Join(m.folder(), id+".json"))
	if err != nil || rec.PID != cmd.Process.Pid {
		_ = cmd.Process.Kill()
		return record{}, ErrStart
	}
	return rec, nil
}

// Attach attaches to a terminal that the machine holds, with output from offset. A newer
// attachment ends the older one.
func (m *Manager) Attach(ctx context.Context, id string, offset uint64) (*Attachment, error) {
	rec, err := m.find(id)
	if err != nil {
		return nil, err
	}
	return m.attach(ctx, rec, offset)
}

func (m *Manager) find(id string) (record, error) {
	if !ValidID(id) {
		return record{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.records()[id]
	if !ok {
		return record{}, ErrNotFound
	}
	return rec, nil
}

func (m *Manager) attach(ctx context.Context, rec record, offset uint64) (*Attachment, error) {
	conn, err := dial(ctx, rec, modeAttach, offset)
	if err != nil {
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(helloLimit))
	kind, payload, err := readFrame(conn)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil || kind != frameAttached || len(payload) != 16 {
		_ = conn.Close()
		return nil, ErrNotFound
	}
	return &Attachment{
		conn: conn, Oldest: binary.BigEndian.Uint64(payload), Next: binary.BigEndian.Uint64(payload[8:]),
	}, nil
}

// Resize sets the size of a terminal.
func (m *Manager) Resize(ctx context.Context, id string, cols, rows uint32) error {
	if !ValidSize(cols, rows) {
		return ErrSize
	}
	return m.control(ctx, id, frameResize, sizePayload(cols, rows))
}

// Close ends the shell of a terminal: a hangup, and a kill after 2 seconds. Its attachment then
// receives the end with the exit code.
func (m *Manager) Close(ctx context.Context, id string) error {
	return m.control(ctx, id, frameClose, nil)
}

// control sends one frame on a connection of its own, which takes no output, and waits for its
// answer.
func (m *Manager) control(ctx context.Context, id string, kind byte, payload []byte) error {
	rec, err := m.find(id)
	if err != nil {
		return err
	}
	conn, err := dial(ctx, rec, modeControl, 0)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(helloLimit))
	if writeFrame(conn, kind, payload) != nil {
		return ErrNotFound
	}
	if answer, _, err := readFrame(conn); err != nil || answer != frameDone {
		return ErrNotFound
	}
	return nil
}

func sizePayload(cols, rows uint32) []byte {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint16(payload, uint16(cols))
	binary.BigEndian.PutUint16(payload[2:], uint16(rows))
	return payload
}

// dial connects to a keeper and says hello.
func dial(ctx context.Context, rec record, mode byte, offset uint64) (net.Conn, error) {
	secret, err := hex.DecodeString(rec.Secret)
	if err != nil || len(secret) != secretBytes {
		return nil, ErrNotFound
	}
	dialCtx, cancel := context.WithTimeout(ctx, dialLimit)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(dialCtx, "unix", rec.Socket)
	if err != nil {
		return nil, ErrNotFound
	}
	hello := make([]byte, 0, 1+secretBytes+8)
	hello = append(hello, mode)
	hello = append(hello, secret...)
	hello = binary.BigEndian.AppendUint64(hello, offset)
	_ = conn.SetWriteDeadline(time.Now().Add(helloLimit))
	if writeFrame(conn, frameHello, hello) != nil {
		_ = conn.Close()
		return nil, ErrNotFound
	}
	_ = conn.SetWriteDeadline(time.Time{})
	return conn, nil
}

// Event is one piece of a terminal's output, a context snapshot, or the end of its shell.
type Event struct {
	// Offset is the offset of the first byte of Data. An offset beyond the end of the previous
	// event says that the output between them is no longer kept.
	Offset uint64
	// Data is at most ChunkBytes of output.
	Data []byte
	// Context is the current owner shell snapshot, independent of the output offset.
	Context *ShellContext
	// Exited says that the shell ended, with ExitCode: its exit status, or 128 and the number of the
	// signal that ended it.
	Exited   bool
	ExitCode int32
}

// Attachment is the one client connection of a terminal that receives its output.
type Attachment struct {
	// Oldest is the oldest offset that the keeper still holds, and Next the offset of the next
	// byte, when the attachment began.
	Oldest, Next uint64

	conn net.Conn
	wmu  sync.Mutex
}

// Receive returns the next event. It returns ErrTaken when a newer attachment took the terminal,
// and ErrDetached after the end of the shell was read, when the attachment was closed, or when the
// keeper is gone.
func (a *Attachment) Receive() (Event, error) {
	kind, payload, err := readFrame(a.conn)
	if err != nil {
		return Event{}, ErrDetached
	}
	switch {
	case kind == frameOutput && len(payload) > 8:
		return Event{Offset: binary.BigEndian.Uint64(payload), Data: payload[8:]}, nil
	case kind == frameContext && len(payload) <= contextFrameLimit:
		var snapshot ShellContext
		if json.Unmarshal(payload, &snapshot) == nil && snapshot.Sequence != 0 {
			return Event{Context: &snapshot}, nil
		}
	case kind == frameExit && len(payload) == 4:
		return Event{Exited: true, ExitCode: int32(binary.BigEndian.Uint32(payload))}, nil
	case kind == frameTaken:
		_ = a.conn.Close()
		return Event{}, ErrTaken
	}
	_ = a.conn.Close()
	return Event{}, ErrDetached
}

// Write sends input to the shell.
func (a *Attachment) Write(data []byte) error {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	for len(data) > 0 {
		size := min(len(data), ChunkBytes)
		if writeFrame(a.conn, frameInput, data[:size]) != nil {
			return ErrDetached
		}
		data = data[size:]
	}
	return nil
}

// Close ends the attachment. The terminal lives on.
func (a *Attachment) Close() error { return a.conn.Close() }

func writeFrame(w io.Writer, kind byte, payload []byte) error {
	frame := make([]byte, 5, 5+len(payload))
	frame[0] = kind
	binary.BigEndian.PutUint32(frame[1:], uint32(len(payload)))
	_, err := w.Write(append(frame, payload...))
	return err
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > frameLimit {
		return 0, nil, ErrDetached
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return head[0], payload, nil
}

// KeeperMain runs the keeper of one shell. The client passes the handoff on standard input and
// reads one ready byte from standard output.
func KeeperMain() int {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, handoffLimit+1))
	var h handoff
	if err != nil || len(data) > handoffLimit || json.Unmarshal(data, &h) != nil || !ValidID(h.ID) ||
		!filepath.IsAbs(h.Cwd) || !filepath.IsAbs(h.Shell) || !filepath.IsAbs(h.Records) ||
		!ValidSize(uint32(h.Cols), uint32(h.Rows)) {
		return 1
	}
	secret, err := hex.DecodeString(h.Secret)
	if err != nil || len(secret) != secretBytes {
		return 1
	}
	if h.ClientWait <= 0 {
		h.ClientWait = defaultClientWait
	}
	k, err := startKeeper(h, secret)
	if err != nil {
		return 1
	}
	_, _ = os.Stdout.Write([]byte{keeperReady})
	// The keeper writes nothing after its ready byte, and holds no descriptor of the client.
	if null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
		for _, fd := range []int{0, 1, 2} {
			_ = unix.Dup2(int(null.Fd()), fd)
		}
		_ = null.Close()
	}
	return k.serve()
}

// keeper holds one shell, or the native program of an agent's interactive keeper (agent.go). The
// latter has no command of its own: its program runs under the agent's guard, and agent says so.
type keeper struct {
	h        handoff
	secret   []byte
	cmd      *exec.Cmd
	agent    *agentTerminal
	master   *os.File
	metadata *os.File
	listener net.Listener
	socket   string
	record   string

	mu      sync.Mutex
	cond    *sync.Cond
	ring    *Ring
	context ShellContext
	// current is the attachment that receives the output, or nil.
	current *attached
	// lastSeen is when the last attachment ended, or when the keeper started.
	lastSeen time.Time
	closing  bool
	ended    bool
	endedAt  time.Time
	code     int32
	// delivered says that an attachment received the end of the shell.
	delivered bool
}

// attached is one attachment of the keeper. Its frames are written one at a time.
type attached struct {
	conn net.Conn
	gone bool
	wmu  sync.Mutex
}

func (a *attached) write(kind byte, payload []byte) error {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	return writeFrame(a.conn, kind, payload)
}

// takenLimit bounds the frame that tells an older attachment that a newer one took the terminal.
const takenLimit = time.Second

func startKeeper(h handoff, secret []byte) (*keeper, error) {
	cmd := exec.Command(h.Shell)
	// A login shell, as a terminal program starts one.
	cmd.Args = []string{"-" + filepath.Base(h.Shell)}
	cmd.Env = h.Env
	cmd.Dir = h.Cwd
	dir, err := os.MkdirTemp(h.SocketBase, socketPrefix)
	if err != nil {
		return nil, ErrStart
	}
	socket := filepath.Join(dir, socketName)
	metadata, writer, err := configureMetadata(cmd, dir)
	if err != nil {
		removeSocket(socket)
		return nil, ErrStart
	}
	if writer != nil {
		defer writer.Close()
	}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: h.Cols, Rows: h.Rows})
	if err != nil {
		if metadata != nil {
			_ = metadata.Close()
		}
		removeSocket(socket)
		return nil, err
	}
	k := &keeper{
		h: h, secret: secret, cmd: cmd, master: master, metadata: metadata, socket: socket,
		ring: NewRing(RingBytes), lastSeen: time.Now(),
		context: ShellContext{Sequence: 1, Directory: directoryLabel(h.Cwd), StartingDirectory: true},
	}
	k.cond = sync.NewCond(&k.mu)
	fail := func() (*keeper, error) {
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		_ = master.Close()
		k.cleanup()
		return nil, ErrStart
	}
	if k.listener, err = net.Listen("unix", k.socket); err != nil {
		return fail()
	}
	data, err := json.Marshal(record{ID: h.ID, PID: os.Getpid(), Socket: k.socket, Secret: h.Secret})
	if err != nil {
		return fail()
	}
	k.record = filepath.Join(h.Records, h.ID+".json")
	temporary := k.record + ".new"
	if os.WriteFile(temporary, data, 0o600) != nil || os.Rename(temporary, k.record) != nil {
		_ = os.Remove(temporary)
		return fail()
	}
	return k, nil
}

// serve runs the keeper until its shell ended and the end was delivered or waited for long enough.
func (k *keeper) serve() int {
	readerDone := make(chan struct{})
	if k.metadata != nil {
		go k.readMetadata()
	}
	go k.readOutput(readerDone)
	go k.wait(readerDone)
	go k.accept()
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for range ticker.C {
		if k.finished() {
			break
		}
	}
	k.cleanup()
	return 0
}

// finished says whether the keeper may end, and hangs up a shell that no client attached for the
// client wait.
func (k *keeper) finished() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	if k.ended {
		if k.delivered {
			return true
		}
		if k.agent != nil {
			// The agent's end is reported on the link. Its terminal ends with its keeper, and an
			// attachment gets the end only while it is there.
			return k.current == nil || now.Sub(k.endedAt) >= agentEndedHold
		}
		return k.current == nil && (k.closing || now.Sub(maxTime(k.endedAt, k.lastSeen)) >= endedHold)
	}
	if k.agent == nil && k.current == nil && !k.closing && now.Sub(k.lastSeen) >= k.h.ClientWait {
		k.hangupLocked()
	}
	return false
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// cleanup removes the record and the socket. The shell ended or is killed.
func (k *keeper) cleanup() {
	if k.metadata != nil {
		_ = k.metadata.Close()
	}
	if k.listener != nil {
		_ = k.listener.Close()
	}
	if k.record != "" {
		_ = os.Remove(k.record)
	}
	if k.socket != "" {
		removeSocket(k.socket)
	}
	if k.cmd != nil && k.cmd.Process != nil {
		_ = unix.Kill(-k.cmd.Process.Pid, unix.SIGKILL)
	}
	k.mu.Lock()
	if k.current != nil {
		_ = k.current.conn.Close()
	}
	k.mu.Unlock()
}

// readOutput keeps the shell's output in the ring until the pseudo-terminal closes.
func (k *keeper) readOutput(done chan<- struct{}) {
	defer close(done)
	buffer := make([]byte, ChunkBytes)
	for {
		n, err := k.master.Read(buffer)
		if n > 0 {
			k.mu.Lock()
			k.ring.Write(buffer[:n])
			if k.agent != nil {
				k.agent.keep(buffer[:n])
			}
			k.cond.Broadcast()
			k.mu.Unlock()
			if k.agent != nil && k.agent.observe != nil {
				k.agent.observe(buffer[:n])
			}
		}
		if err != nil {
			return
		}
	}
}

// wait records the end of the shell, after the output that it wrote before its end.
func (k *keeper) wait(readerDone <-chan struct{}) {
	_ = k.cmd.Wait()
	code := int32(k.cmd.ProcessState.ExitCode())
	if status, ok := k.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		code = 128 + int32(status.Signal())
	}
	// A program that the shell left in the background may hold the pseudo-terminal open.
	select {
	case <-readerDone:
	case <-time.After(drainLimit):
	}
	_ = k.master.Close()
	k.mu.Lock()
	k.ended, k.endedAt, k.code = true, time.Now(), code
	if k.context.Command != "" {
		k.context.Sequence++
		k.context.Command = ""
	}
	k.cond.Broadcast()
	k.mu.Unlock()
}

// hangupLocked ends the shell: a hangup of its session, and a kill after the grace.
func (k *keeper) hangupLocked() {
	if k.closing || k.ended {
		k.closing = true
		return
	}
	k.closing = true
	pid := k.cmd.Process.Pid
	_ = unix.Kill(-pid, unix.SIGHUP)
	_ = unix.Kill(pid, unix.SIGHUP)
	time.AfterFunc(hangupGrace, func() {
		k.mu.Lock()
		ended := k.ended
		k.mu.Unlock()
		if !ended {
			_ = unix.Kill(-pid, unix.SIGKILL)
		}
	})
}

func (k *keeper) accept() {
	for {
		conn, err := k.listener.Accept()
		if err != nil {
			return
		}
		go k.handle(conn)
	}
}

// handle checks the hello of a connection and serves it.
func (k *keeper) handle(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(helloLimit))
	kind, payload, err := readFrame(conn)
	if err != nil || kind != frameHello || len(payload) != 1+secretBytes+8 ||
		subtle.ConstantTimeCompare(payload[1:1+secretBytes], k.secret) != 1 {
		_ = conn.Close()
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	offset := binary.BigEndian.Uint64(payload[1+secretBytes:])
	switch payload[0] {
	case modeAttach:
		k.attach(conn, offset)
	case modeControl:
		k.control(conn)
	default:
		_ = conn.Close()
	}
}

// attach makes conn the attachment that receives the output, from offset, and ends the older one.
func (k *keeper) attach(conn net.Conn, offset uint64) {
	a := &attached{conn: conn}
	k.mu.Lock()
	if old := k.current; old != nil {
		old.gone = true
		go func() {
			_ = old.conn.SetWriteDeadline(time.Now().Add(takenLimit))
			_ = old.write(frameTaken, nil)
			_ = old.conn.Close()
		}()
	}
	k.current = a
	start, _ := k.ring.Since(offset, 0)
	oldest, next := k.ring.Oldest(), k.ring.Next()
	var replay []byte
	if k.agent != nil {
		start = next
		oldest = max(start, offset)
		replay = k.agent.screen.Replay()
		next = oldest + uint64(len(replay))
	}
	k.cond.Broadcast()
	k.mu.Unlock()
	go k.send(a, start, oldest, next, replay)
	for {
		kind, payload, err := readFrame(conn)
		if err != nil {
			k.detach(a)
			return
		}
		k.apply(kind, payload)
	}
}

// detach ends an attachment.
func (k *keeper) detach(a *attached) {
	k.mu.Lock()
	a.gone = true
	if k.current == a {
		k.current = nil
		k.lastSeen = time.Now()
	}
	k.cond.Broadcast()
	k.mu.Unlock()
	_ = a.conn.Close()
}

// send writes the attachment's head, then the output from start as it comes, then the end.
func (k *keeper) send(a *attached, cursor, oldest, next uint64, replay []byte) {
	head := binary.BigEndian.AppendUint64(nil, oldest)
	head = binary.BigEndian.AppendUint64(head, next)
	if a.write(frameAttached, head) != nil {
		k.detach(a)
		return
	}
	bias := uint64(0)
	if replay != nil {
		bias = next - cursor
		if err := a.replay(oldest, replay); err != nil {
			k.detach(a)
			return
		}
	}
	var sequence uint64
	for {
		k.mu.Lock()
		for !a.gone && cursor >= k.ring.Next() && sequence == k.context.Sequence && !k.ended {
			k.cond.Wait()
		}
		if a.gone {
			k.mu.Unlock()
			return
		}
		start, data := k.ring.Since(cursor, ChunkBytes)
		finished := k.ended && start+uint64(len(data)) >= k.ring.Next()
		code := k.code
		snapshot := k.context
		k.mu.Unlock()
		if sequence != snapshot.Sequence {
			payload, err := json.Marshal(snapshot)
			if err != nil || a.write(frameContext, payload) != nil {
				k.detach(a)
				return
			}
			sequence = snapshot.Sequence
		}
		if len(data) > 0 {
			if a.write(frameOutput, append(binary.BigEndian.AppendUint64(nil, start+bias), data...)) != nil {
				k.detach(a)
				return
			}
		}
		cursor = start + uint64(len(data))
		if finished {
			if a.write(frameExit, binary.BigEndian.AppendUint32(nil, uint32(code))) == nil {
				k.mu.Lock()
				k.delivered = true
				k.mu.Unlock()
			}
			return
		}
	}
}

// control answers the frames of a connection that takes no output.
func (k *keeper) control(conn net.Conn) {
	defer conn.Close()
	for {
		_ = conn.SetReadDeadline(time.Now().Add(helloLimit))
		kind, payload, err := readFrame(conn)
		if err != nil {
			return
		}
		k.apply(kind, payload)
		if writeFrame(conn, frameDone, nil) != nil {
			return
		}
	}
}

// apply runs one frame of a client: input, a size, a close or a ping.
func (k *keeper) apply(kind byte, payload []byte) {
	switch kind {
	case frameInput:
		k.input(payload)
	case frameResize:
		if len(payload) == 4 {
			cols, rows := binary.BigEndian.Uint16(payload), binary.BigEndian.Uint16(payload[2:])
			if ValidSize(uint32(cols), uint32(rows)) {
				if k.agent != nil {
					_ = k.resizeAgent(cols, rows)
				} else {
					_ = pty.Setsize(k.master, &pty.Winsize{Cols: cols, Rows: rows})
				}
			}
		}
	case frameClose:
		if k.agent != nil {
			// An agent's program ends with its agent, never with a close of its terminal.
			return
		}
		k.mu.Lock()
		k.hangupLocked()
		k.mu.Unlock()
	case framePing:
	}
}
