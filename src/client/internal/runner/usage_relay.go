package runner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The usage relay of a Codex start.
//
// The pinned Codex adapter 2.12.1 merges Codex's account/rateLimits/updated into its own state and
// sends no ACP event for it. The runner therefore points the adapter's CODEX_PATH at a small script
// in a private folder of the start, which runs the client executable in the role usage-relay. The
// relay verifies the pinned Codex program by its digest and runs it with the adapter's arguments
// and pipes. It copies every byte of Codex's output to the adapter unchanged, and reads only the
// complete lines of two allowlisted notifications, each at most 64 kibibytes: a limit update and an
// account update. It sends them to the runner over a socket in a private folder, after the start's
// token. A failure to observe leaves the forwarding intact, and the relay logs no frame. The
// socket's place and token are in a private file beside the script, and Codex receives none of
// them.
//
// The runner turns a limit update into a sparse reading of the start's bound account. An account
// update means that Codex's sign-in changed under the session: later limit updates of that
// process are dropped, because the runner cannot bind them again to a verified account.

const (
	// UsageRelayRole is the client executable's role of the usage relay.
	UsageRelayRole = "usage-relay"

	usageRelayConfig     = "relay.json"
	usageRelayScript     = "codex"
	usageRelaySocketName = "usage.sock"
	usageRelayLineLimit  = 64 << 10
	usageRelayDialLimit  = 2 * time.Second
	usageRelayTokenBytes = 32
	// usageRelayConnections bounds the relays that the runner serves at once.
	usageRelayConnections = 64
)

// usageRelaySetup is the relay's private file.
type usageRelaySetup struct {
	ExternalCodex string `json:",omitempty"`
	Socket        string
	Token         string
	Codex         string
	Digest        string
}

// UsageRelayMain runs the relay with the folder of its script and Codex's arguments.
func UsageRelayMain(dir string, args []string) int {
	return runUsageRelay(dir, args, os.Stdin, os.Stdout)
}

func runUsageRelay(dir string, args []string, stdin io.Reader, stdout io.Writer) int {
	setup, ok := readUsageRelaySetup(dir)
	if !ok {
		return 1
	}
	codex, ok := openVerifiedProgram(setup.Codex, setup.Digest)
	if !ok {
		return 1
	}
	defer codex.Close()
	cmd := exec.Command(setup.Codex, args...)
	cmd.Stderr = os.Stderr
	var requests io.WriteCloser
	var err error
	if setup.ExternalCodex != "" {
		if len(args) == 0 || args[0] != "app-server" {
			return 1
		}
		requests, err = cmd.StdinPipe()
		if err != nil {
			return 1
		}
	} else {
		cmd.Stdin = stdin
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return 1
	}
	if err := cmd.Start(); err != nil {
		return 1
	}
	if requests != nil {
		go func() {
			defer requests.Close()
			if forwardExternalCodex(stdin, requests, setup.ExternalCodex) != nil {
				_ = cmd.Process.Kill()
			}
		}()
	}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, unix.SIGTERM, unix.SIGINT, unix.SIGHUP)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			_ = cmd.Process.Signal(sig)
		}
	}()
	observer := &usageRelayObserver{socket: setup.Socket, token: setup.Token}
	defer observer.close()
	forwardUsageRelay(output, stdout, observer.observe)
	err = cmd.Wait()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		return exit.ExitCode()
	default:
		return 1
	}
}

func readUsageRelaySetup(dir string) (usageRelaySetup, bool) {
	var setup usageRelaySetup
	if !filepath.IsAbs(dir) {
		return setup, false
	}
	path := filepath.Join(dir, usageRelayConfig)
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return setup, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o077 != 0 ||
		int(stat.Uid) != os.Geteuid() || stat.Size > 16<<10 {
		return setup, false
	}
	data, err := io.ReadAll(io.LimitReader(file, 16<<10))
	if err != nil || json.Unmarshal(data, &setup) != nil || !filepath.IsAbs(setup.Codex) || !filepath.IsAbs(setup.Socket) {
		return setup, false
	}
	return setup, true
}

// openVerifiedProgram opens a program whose bytes match digest, and keeps it open while it runs,
// so that a replacement of the same name is another file.
func openVerifiedProgram(path, digest string) (*os.File, bool) {
	want, err := hex.DecodeString(digest)
	if err != nil || len(want) != sha256.Size {
		return nil, false
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	file := os.NewFile(uintptr(fd), path)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o022 != 0 ||
		(stat.Uid != 0 && int(stat.Uid) != os.Geteuid()) {
		_ = file.Close()
		return nil, false
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil || subtle.ConstantTimeCompare(hash.Sum(nil), want) != 1 {
		_ = file.Close()
		return nil, false
	}
	var named unix.Stat_t
	if unix.Lstat(path, &named) != nil || named.Dev != stat.Dev || named.Ino != stat.Ino {
		_ = file.Close()
		return nil, false
	}
	return file, true
}

// forwardUsageRelay copies every byte of from to to as it arrives, and gives observe each complete
// line of at most usageRelayLineLimit bytes. A longer line is forwarded and not observed.
func forwardUsageRelay(from io.Reader, to io.Writer, observe func([]byte)) {
	chunk := make([]byte, 32<<10)
	var line []byte
	skipping := false
	for {
		n, err := from.Read(chunk)
		if n > 0 {
			if _, werr := to.Write(chunk[:n]); werr != nil {
				return
			}
			rest := chunk[:n]
			for len(rest) > 0 {
				at := bytes.IndexByte(rest, '\n')
				piece := rest
				if at >= 0 {
					piece = rest[:at]
				}
				if !skipping {
					if len(line)+len(piece) > usageRelayLineLimit {
						skipping, line = true, line[:0]
					} else {
						line = append(line, piece...)
					}
				}
				if at < 0 {
					break
				}
				if !skipping {
					observe(line)
				}
				line, skipping, rest = line[:0], false, rest[at+1:]
			}
		}
		if err != nil {
			return
		}
	}
}

// usageRelayObserver sends the allowlisted notifications to the runner. The first failure stops
// observation for the life of the relay.
type usageRelayObserver struct {
	socket, token string
	conn          net.Conn
	failed        bool
}

func (o *usageRelayObserver) observe(line []byte) {
	if o.failed || !bytes.Contains(line, []byte(`"account/`)) {
		return
	}
	var frame struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(line, &frame) != nil || len(frame.ID) != 0 {
		return
	}
	var message []byte
	switch frame.Method {
	case "account/rateLimits/updated":
		var params struct {
			RateLimits json.RawMessage `json:"rateLimits"`
		}
		if json.Unmarshal(frame.Params, &params) != nil || len(params.RateLimits) == 0 {
			return
		}
		message, _ = json.Marshal(map[string]json.RawMessage{"limits": params.RateLimits})
	case "account/updated":
		message = []byte(`{"account":true}`)
	default:
		return
	}
	if o.conn == nil {
		conn, err := net.DialTimeout("unix", o.socket, usageRelayDialLimit)
		if err != nil {
			o.failed = true
			return
		}
		o.conn = conn
		if !o.write([]byte(o.token)) {
			return
		}
	}
	o.write(message)
}

func (o *usageRelayObserver) write(message []byte) bool {
	_ = o.conn.SetWriteDeadline(time.Now().Add(usageRelayDialLimit))
	if _, err := o.conn.Write(append(message, '\n')); err != nil {
		o.failed = true
		_ = o.conn.Close()
		return false
	}
	return true
}

func (o *usageRelayObserver) close() {
	if o.conn != nil {
		_ = o.conn.Close()
	}
}

// usageRelays is the runner's side: one socket, and the starts whose relays may send to it.
type usageRelays struct {
	mu       sync.Mutex
	listener net.Listener
	path     string
	// starts maps a token's digest to the receiver of its start's limits.
	starts map[[32]byte]*usageRelayStart
}

type usageRelayStart struct {
	limits func(*linkv1.AccountLimitReading)
	dir    string
}

// prepareCodexRelay points a Codex start's adapter at the relay. A start without a bound account,
// without a verified Codex program or without the client executable runs Codex directly. It
// returns the removal of the relay's folder, which the start calls when it ends.
func (r *Runner) prepareCodexRelay(launch *adapterLaunch, limits func(*linkv1.AccountLimitReading)) func() {
	if limits == nil || launch.CodexOverride == "" || !filepath.IsAbs(r.opts.HelperExecutable) {
		return func() {}
	}
	digest, ok := launch.Members[launch.CodexOverride]
	if !ok {
		return func() {}
	}
	socket, err := r.openUsageRelaySocket()
	if err != nil {
		return func() {}
	}
	dir, err := os.MkdirTemp(r.dir, "relay-")
	if err != nil {
		return func() {}
	}
	remove := func() { _ = os.RemoveAll(dir) }
	token := make([]byte, usageRelayTokenBytes)
	if _, err := rand.Read(token); err != nil {
		remove()
		return func() {}
	}
	var external string
	if launch.Sandbox != nil {
		external = launch.Sandbox.ExternalCodex
	}
	setup, _ := json.Marshal(usageRelaySetup{
		ExternalCodex: external,
		Socket:        socket, Token: hex.EncodeToString(token), Codex: launch.CodexOverride, Digest: hex.EncodeToString(digest[:]),
	})
	script := "#!/bin/sh\nexec " + shellQuote(r.opts.HelperExecutable) + " " + UsageRelayRole + " " + shellQuote(dir) + " \"$@\"\n"
	scriptPath := filepath.Join(dir, usageRelayScript)
	configPath := filepath.Join(dir, usageRelayConfig)
	if strings.ContainsAny(dir+r.opts.HelperExecutable, "\x00\n") ||
		os.WriteFile(configPath, setup, 0o600) != nil ||
		os.WriteFile(scriptPath, []byte(script), 0o500) != nil {
		remove()
		return func() {}
	}
	key := sha256.Sum256([]byte(hex.EncodeToString(token)))
	r.relays.mu.Lock()
	if r.relays.starts == nil {
		r.relays.starts = make(map[[32]byte]*usageRelayStart)
	}
	r.relays.starts[key] = &usageRelayStart{limits: limits, dir: dir}
	r.relays.mu.Unlock()
	members := make(map[string][32]byte, len(launch.Members)+2)
	for path, sum := range launch.Members {
		members[path] = sum
	}
	members[scriptPath] = sha256.Sum256([]byte(script))
	if launch.Sandbox != nil {
		// The relay needs only its checked configuration file and its socket in the sandbox.
		members[configPath] = sha256.Sum256(setup)
		box := *launch.Sandbox
		box.RelaySocket = socket
		if box.GlobalChat {
			box.ClientProgram = r.opts.HelperExecutable
		}
		launch.Sandbox = &box
	}
	launch.Members, launch.CodexOverride = members, scriptPath
	return func() {
		r.relays.mu.Lock()
		delete(r.relays.starts, key)
		r.relays.mu.Unlock()
		remove()
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// openUsageRelaySocket listens once, beside the tools socket, and serves until the runner stops.
func (r *Runner) openUsageRelaySocket() (string, error) {
	r.relays.mu.Lock()
	defer r.relays.mu.Unlock()
	if r.relays.listener != nil {
		return r.relays.path, nil
	}
	path := filepath.Join(r.dir, usageRelaySocketName)
	if r.opts.toolsSocket != "" {
		path = filepath.Join(filepath.Dir(r.opts.toolsSocket), usageRelaySocketName)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return "", errGuardJournal
		}
		if err := os.Remove(path); err != nil {
			return "", err
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		_ = listener.Close()
		return "", errRunnerStopping
	}
	r.relays.listener, r.relays.path = listener, path
	r.workers.Go(func() { r.serveUsageRelays(listener) })
	r.mu.Unlock()
	return path, nil
}

func (r *Runner) serveUsageRelays(listener net.Listener) {
	stop := context.AfterFunc(r.ctx, func() { _ = listener.Close() })
	defer stop()
	defer listener.Close()
	slots := make(chan struct{}, usageRelayConnections)
	var relays sync.WaitGroup
	defer relays.Wait()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if r.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		relays.Go(func() {
			defer func() { <-slots }()
			r.serveUsageRelay(conn)
		})
	}
}

// serveUsageRelay reads one relay's lines. The first names its start by token.
func (r *Runner) serveUsageRelay(conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(r.ctx, func() { _ = conn.Close() })
	defer stop()
	reader := bufio.NewReaderSize(conn, 4096)
	readLine := func() ([]byte, bool) {
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return nil, false
		}
		return bytes.TrimSuffix(line, []byte("\n")), true
	}
	_ = conn.SetReadDeadline(time.Now().Add(usageRelayDialLimit))
	token, ok := readLine()
	if !ok {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	r.relays.mu.Lock()
	start := r.relays.starts[sha256.Sum256(token)]
	r.relays.mu.Unlock()
	if start == nil {
		return
	}
	lines := bufio.NewScanner(reader)
	lines.Buffer(make([]byte, 4096), usageRelayLineLimit+64)
	for lines.Scan() {
		var message struct {
			Limits  *codexSnapshot `json:"limits"`
			Account bool           `json:"account"`
		}
		if json.Unmarshal(lines.Bytes(), &message) != nil {
			return
		}
		if message.Account {
			// The sign-in changed under the process. Its later limits cannot be bound again.
			return
		}
		if message.Limits == nil {
			continue
		}
		id := "codex"
		if message.Limits.LimitID != nil {
			id = *message.Limits.LimitID
		}
		for _, reading := range codexReadings(id, message.Limits) {
			start.limits(reading)
		}
	}
}

// endCodexRelay removes a start's relay once.
func (r *Runner) endCodexRelay(l *lead) {
	r.mu.Lock()
	done := l.relayDone
	l.relayDone = nil
	r.mu.Unlock()
	if done != nil {
		done()
	}
}
