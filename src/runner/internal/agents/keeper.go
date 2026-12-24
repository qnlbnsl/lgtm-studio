package agents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

// The keeper of an agent is a process of the runner program, started with the role agent-keeper.
// It holds the agent's session in an agent supervisor of its own, which starts the agent under the guard of
// sprint 9 as before: keeper, supervisor, the guard's leader and the adapter. The keeper leads a
// session of its own, so neither the runner's end nor a signal to the runner's group reaches it.
// It serves the keeper protocol on a socket in its folder, and it ends its agent only on EndNow, on
// SIGTERM, or after an hour without any runner.

// keeperHandoff is what the runner gives a new keeper, on a pipe.
type keeperHandoff struct {
	MachineID   string
	ParentPID   int
	JournalPath string
	Dir         string
	// Request is the encoded StartAgent.
	Request   []byte
	StartID   string
	Launch    adapterLaunch
	Env       []string
	RunID     string
	Workspace string
	Checkout  string
	Branch    *string `json:",omitempty"`
	Unborn    bool    `json:",omitempty"`
	// Roots are the root commits of the attached folder that the runner opened for the start, which
	// the keeper's start report carries (issue 2033).
	Roots        []string      `json:",omitempty"`
	StartupLimit time.Duration `json:",omitempty"`
	// RunnerWait is how long the keeper waits without any runner. Zero means one hour.
	RunnerWait time.Duration `json:",omitempty"`
	// SocketDir is the short private folder of the keeper's sockets, made by the runner.
	SocketDir string
	// Attachments is the runner's folder of attached files. The keeper's agent supervisor checks a message's
	// files in it before it writes the prompt, and names the agent's folder in it to the session.
	Attachments string `json:",omitempty"`
	// Checkpoints says that the runner runs with checkpoints, which only tests do. The keeper then
	// relays the checkpoints that only its own agent supervisor reaches.
	Checkpoints bool `json:",omitempty"`
	// TerminalRecords is the runner's folder of the terminals' records, in which the keeper of an
	// interactive start registers its program's terminal (interactive.go).
	TerminalRecords string `json:",omitempty"`
	// A keeper has no search path. Only a repository chat needs the runner's
	// resolved Git executable to verify edits against the index and blobs.
	PromotionGit string `json:",omitempty"`
	// Secrets are the secrets of the runner's filter when it started the keeper, so that the keeper
	// never screens its agent's output with an empty list. They are the runner's frame 1 (issue
	// 1876).
	Secrets []string `json:",omitempty"`
}

const (
	keeperHandoffFD = 3
	keeperLeaseFD   = 4
	keeperDirFD     = 5
	keeperStatusFD  = 6

	// keeperReady is the byte that the keeper writes once its record and its socket are ready.
	keeperReady = 'k'
	// A refused keeper returns its startup error on the same pipe.
	keeperRefused      = 'f'
	keeperRefusalLimit = 1024
	// keeperHandoffLimit bounds the handoff. A StartAgent is at most 64 kibibytes.
	keeperHandoffLimit = 1 << 20
	// keeperAttachLimit bounds the wait for the first frame of a connection.
	keeperAttachLimit = 10 * time.Second
	// keeperAttachedBudget bounds the commands that Attached names, below the frame limit.
	keeperAttachedBudget = keeperFrameLimit - 8<<10
	// keeperSelfEndLimit bounds the wait for the agent's end after the keeper ended the agent by
	// itself, on SIGTERM or after its wait without any runner. The keeper then ends anyway, and its
	// agent supervisor's shutdown ends what is left of the agent.
	keeperSelfEndLimit = acpCleanupLimit + 2*time.Second
)

// A runner waits keeperEndLimit for a keeper to end. This constant does not compile when the
// keeper's own wait and its agent supervisor's shutdown no longer fit inside.
const _ = uint64(keeperEndLimit - keeperSelfEndLimit - acpCleanupLimit)

var errKeeperStart = errors.New("runner: the keeper could not start")

func writeKeeperRefusal(status *os.File, cause error) {
	message := cause.Error()
	_, _ = status.Write(append([]byte{keeperRefused}, message[:min(len(message), keeperRefusalLimit)]...))
}

// keeper is the state of one keeper process.
type keeper struct {
	handoff  keeperHandoff
	request  *linkv1.StartAgent
	secret   []byte
	program  []byte
	listener net.Listener
	socket   string
	lease    *os.File
	checkout *os.File
	inner    *Runner
	filter   keeperFilter
	ctx      context.Context
	stop     context.CancelFunc

	// gitIdentity is the Git association of the checkout that the runner's start saw, from the
	// prepared record. The release of the keeper's agent supervisor requires it (issue 1783).
	gitIdentity *folders.GitIdentity

	mu          sync.Mutex
	conn        *keeperConn
	reports     []*keeperv1.Report
	reportBytes int
	// screenLengths holds, for each kept piece of text, the length of the filter's list that
	// screened it (issue 1876).
	screenLengths map[uint64]int
	// left follows the texts of the reports that a runner took, and sent those that the attached runner
	// got (keeper_resend.go).
	left, sent   pieceGuard
	sequence     uint64
	space        chan struct{}
	commands     []*keeperv1.TakenCommand
	byCommand    map[string]*keeperv1.TakenCommand
	tools        map[string]*keeperWait[*keeperv1.ToolAnswer]
	toolOrder    []string
	guidance     *keeperWait[*keeperv1.Instructions]
	gone         *keeperv1.GroupGone
	ending       bool
	acknowledged bool
	changed      chan struct{}

	// settledAt is the sequence of the last report before each command's outcome. Attached names an
	// outcome only when the runner took every report up to it.
	settledAt map[string]uint64

	// The handover to a keeper of the runner's current build. handing says that a runner asked for
	// it. inputClosed says that the keeper closed the adapter's input at an idle moment, with the
	// session handSession. forced says that the adapter did not end in time and was stopped.
	// handed is the frame that names the saved session once the group is gone.
	handing     bool
	inputClosed bool
	forced      bool
	handSession string
	handed      *keeperv1.HandedOver
	// requests is the highest request number of the start: from the journal, or from a reported
	// RequestAsked of this keeper's session.
	requests uint64

	// The checkpoints of the keeper's agent supervisor that wait for a runner's CheckpointPassed, in order.
	checkpoints     map[uint64]*keeperWait[*keeperv1.CheckpointPassed]
	checkpointOrder []uint64
	checkpointID    uint64
}

// keeperWait is one question of the keeper that waits for the runner's answer.
type keeperWait[T any] struct {
	frame  *keeperv1.KeeperFrame
	done   chan struct{}
	answer T
}

// privateKeeperFolder reports whether a path is a folder of this user that only this user can use.
func privateKeeperFolder(path string) bool {
	return isPrivateHarnessFolder(path)
}

// validKeeperSocketDir reports whether a path names a keeper's socket folder.
func validKeeperSocketDir(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path &&
		strings.HasPrefix(filepath.Base(path), keeperSocketPrefix) &&
		len(path)+1+max(len(keeperSocketName), len(keeperToolsSocketName)) < keeperSocketLimit
}

// openKeeper checks the handoff against the journal, opens the socket and writes the keeper's
// record. Nothing of the agent runs yet.
func openKeeper(handoff keeperHandoff, lease, dir *os.File) (*keeper, error) {
	journalDir := filepath.Dir(handoff.JournalPath)
	if handoff.ParentPID <= 1 || handoff.ParentPID != os.Getppid() ||
		!filepath.IsAbs(handoff.JournalPath) || filepath.Clean(handoff.JournalPath) != handoff.JournalPath ||
		filepath.Ext(handoff.JournalPath) != ".json" || filepath.Dir(handoff.Dir) != journalDir ||
		filepath.Clean(handoff.Dir) != handoff.Dir || !validGuardLease(handoff.JournalPath, lease) {
		return nil, errors.New("invalid keeper journal or lease in the handoff")
	}
	request := &linkv1.StartAgent{}
	if proto.Unmarshal(handoff.Request, request) != nil {
		return nil, errors.New("invalid start request in the keeper handoff")
	}
	record, err := readGuardJournal(handoff.JournalPath)
	if err != nil || !record.pendingWithoutLaunch() || !record.matchesDirectory(dir) ||
		record.StartID != handoff.StartID || record.AgentID != request.GetAgentId() ||
		record.CheckoutPath != handoff.Checkout || !record.matchesChatScope(request) ||
		request.GetGlobalChat() && !validGlobalLaunch(handoff.Launch, request, handoff.StartID, handoff.Checkout) {
		return nil, errors.New("the keeper handoff does not match its prepared journal")
	}
	if !privateKeeperFolder(handoff.Dir) || !validKeeperSocketDir(handoff.SocketDir) ||
		!privateKeeperFolder(handoff.SocketDir) {
		return nil, errors.New("the keeper state or socket folder is invalid")
	}
	if startToolScope(request).repositoryChat {
		// The leased journal is in the runner's agent supervisor directory. Do not
		// accept a separate writable path from the start or the adapter.
		root := filepath.Dir(journalDir)
		if filepath.Base(journalDir) != "runner" || !privateKeeperFolder(journalDir) ||
			!privateKeeperFolder(root) || state.CheckParents(root) != nil ||
			handoff.Launch.Sandbox != nil && handoff.Launch.Sandbox.StateFolder != root {
			return nil, errors.New("the repository chat's state folder is invalid")
		}
		if !filepath.IsAbs(handoff.PromotionGit) || filepath.Clean(handoff.PromotionGit) != handoff.PromotionGit {
			return nil, errors.New("the repository chat's Git path is invalid")
		}
	}
	secret := make([]byte, keeperSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("make the keeper's attach secret: %w", err)
	}
	self, err := nativeGuardProcess(os.Getpid())
	boot, bootErr := nativeGuardBoot()
	if err != nil || bootErr != nil || self.start == 0 {
		return nil, errors.New("the keeper could not establish its process or boot identity")
	}
	socket := filepath.Join(handoff.SocketDir, keeperSocketName)
	_ = os.Remove(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return nil, fmt.Errorf("listen on the keeper socket: %w", err)
	}
	record.Phase = guardKept
	record.KeeperPID, record.KeeperStartTime, record.KeeperBoot = os.Getpid(), self.start, boot
	record.KeeperSecret, record.KeeperDir = hex.EncodeToString(secret), handoff.Dir
	record.KeeperSocket = socket
	if err := writeGuardJournal(handoff.JournalPath, record); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("save the keeper journal: %w", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	k := &keeper{
		handoff: handoff, request: request, secret: secret, program: programSHA256(),
		listener: listener, socket: socket, lease: lease, checkout: dir, gitIdentity: record.GitIdentity, ctx: ctx, stop: stop,
		space: make(chan struct{}), byCommand: make(map[string]*keeperv1.TakenCommand),
		tools: make(map[string]*keeperWait[*keeperv1.ToolAnswer]), changed: make(chan struct{}, 1),
		requests: record.Requests,
	}
	k.filter.handoff(handoff.Secrets)
	return k, nil
}

// programSHA256 returns the SHA-256 of the running program, or nil when it cannot be read.
func programSHA256() []byte {
	path, err := os.Executable()
	if err != nil {
		return nil
	}
	return fileSHA256(path)
}

// fileSHA256 returns the SHA-256 of a program file, or nil when it cannot be read.
func fileSHA256(path string) []byte {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return nil
	}
	return hash.Sum(nil)
}

func (k *keeper) close() {
	_ = k.listener.Close()
	_ = os.Remove(k.socket)
	removeKeeperSockets(k.handoff.SocketDir)
	closeGuardFiles(k.lease, k.checkout)
	k.stop()
}

// run starts the agent and serves runners until the agent is gone and a runner took the end.
func (k *keeper) run() int {
	defer k.close()
	// A hangup or an interrupt changes nothing. They are caught rather than ignored, so the agent's
	// processes start with the default disposition. SIGTERM ends the agent as a stop does.
	quiet := make(chan os.Signal, 1)
	signal.Notify(quiet, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(quiet)
	go func() {
		for range quiet {
		}
	}()
	terms := make(chan os.Signal, 1)
	signal.Notify(terms, syscall.SIGTERM)
	defer signal.Stop(terms)
	// A write to a closed pipe fails instead of ending the keeper with its agent.
	signal.Ignore(syscall.SIGPIPE)

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil)).With("start_id", k.handoff.StartID)
	helper, err := os.Executable()
	if err != nil {
		logger.Warn("Keeper could not find the guard executable", "cause", err)
		return 1
	}
	inner, err := New(k.ctx, Options{
		StateDir: k.handoff.Dir, MachineID: k.handoff.MachineID, Env: k.handoff.Env, Limit: 1, HelperExecutable: helper,
		Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
			return k.handoff.Launch, nil
		},
		Filter: k.filter.outputFilter(), maskAntigravity: func(values ...string) {
			k.filter.add(stringBytes(values))
		}, RunID: k.handoff.RunID, Emit: k.emit, SpaceAvailable: k.spaceAvailable,
		Instructions: k, Tools: k, Workspace: k.handoff.Workspace, GuardStartupLimit: k.handoff.StartupLimit,
		Checkpoint:  k.innerCheckpoint(),
		Logger:      logger,
		toolsSocket: filepath.Join(k.handoff.SocketDir, keeperToolsSocketName), requestsBefore: k.requests,
		attachmentsRoot: k.handoff.Attachments, terminalRecords: k.handoff.TerminalRecords,
		promotionStateDir: filepath.Dir(filepath.Dir(k.handoff.JournalPath)),
		promotionGit:      k.handoff.PromotionGit,
		keeperCheckout: withRoots(folders.ReopenReserved(k.checkout, k.handoff.Checkout, k.handoff.Branch, k.handoff.Unborn,
			k.gitIdentity, true), k.handoff.Roots),
		keepMarker: keepMarkerFor(k.handoff.JournalPath),
	})
	if err != nil {
		logger.Warn("Keeper could not prepare the agent runner", "cause", err)
		return 1
	}
	k.inner = inner
	start, err := inner.Admit(&linkv1.Command{
		Id: k.handoff.StartID, Action: &linkv1.Command_StartAgent{StartAgent: k.request},
	}, nil)
	if err != nil {
		logger.Warn("Keeper refused the agent start", "cause", err)
		return 1
	}
	go func() { _, _ = start(k.ctx) }()
	go k.accept()

	wait := k.runnerWait()
	detached := time.Now()
	// endBy is set once the keeper ended the agent by itself. The agent's end may never arrive, for
	// example when the state folder is gone, so the keeper waits for it only until endBy.
	var endBy time.Time
	selfEnd := func() {
		k.endNow()
		if endBy.IsZero() {
			endBy = time.Now().Add(keeperSelfEndLimit)
		}
	}
	for {
		k.mu.Lock()
		// A handover ends the agent as well, with its session saved.
		gone, attached, acknowledged := k.gone != nil || k.handed != nil, k.conn != nil, k.acknowledged
		k.mu.Unlock()
		if gone && acknowledged {
			break
		}
		var deadline time.Time
		switch {
		case !endBy.IsZero():
			deadline = endBy
		case attached:
			detached = time.Time{}
		case detached.IsZero():
			detached = time.Now()
		}
		if endBy.IsZero() && !attached {
			deadline = detached.Add(wait)
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			if gone || !endBy.IsZero() {
				break
			}
			// An hour without any runner: the agent ends as a stop ends it. endNow runs once, and
			// the next pass waits until endBy.
			selfEnd()
			continue
		}
		var expire <-chan time.Time
		var timer *time.Timer
		if !deadline.IsZero() {
			timer = time.NewTimer(time.Until(deadline))
			expire = timer.C
		}
		select {
		case <-terms:
			selfEnd()
		case <-expire:
		case <-k.changed:
		}
		if timer != nil {
			timer.Stop()
		}
	}
	return k.finish()
}

func (k *keeper) runnerWait() time.Duration {
	if k.handoff.RunnerWait > 0 {
		return k.handoff.RunnerWait
	}
	return keeperClientWait
}

// finish ends the keeper after the agent is gone.
func (k *keeper) finish() int {
	ctx, cancel := context.WithTimeout(context.Background(), acpCleanupLimit)
	defer cancel()
	_ = k.inner.Shutdown(ctx)
	k.mu.Lock()
	conn := k.conn
	k.mu.Unlock()
	if conn != nil {
		conn.close()
	}
	return 0
}

// wake tells the main loop that its state changed.
func (k *keeper) wake() {
	select {
	case k.changed <- struct{}{}:
	default:
	}
}

// endNow ends the agent at once, as a stop does. The keeper keeps the end as the runner's ack. Once
// the agent is gone or handed over, EndNow is only the runner's word that it took that end: a stop
// then would release the start a second time and report a second end, which a runner could read
// before the keeper ends and take for a failed handover (issue 1882).
func (k *keeper) endNow() {
	k.mu.Lock()
	k.acknowledged = true
	over := k.gone != nil || k.handed != nil
	k.mu.Unlock()
	if over {
		k.wake()
		return
	}
	k.stopAgent()
}

// stopAgent ends the agent once, as a stop does. A start that still waits for its instructions
// is told at once that it gets none, because it will never spawn (issue 1888).
func (k *keeper) stopAgent() {
	k.mu.Lock()
	ending := k.ending
	k.ending = true
	guidance := k.guidance
	k.guidance = nil
	k.mu.Unlock()
	if guidance != nil {
		close(guidance.done)
	}
	k.wake()
	if ending {
		return
	}
	stop, err := k.inner.Admit(&linkv1.Command{
		Id: "end-now", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
			AgentId: k.request.GetAgentId(), StartId: k.handoff.StartID,
		}},
	}, nil)
	if err == nil {
		go func() { _, _ = stop(k.ctx) }()
	}
}

// accept serves the keeper's socket until the keeper ends.
func (k *keeper) accept() {
	for {
		conn, err := k.listener.Accept()
		if err != nil {
			if k.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		go k.serve(conn)
	}
}

// serve checks a client's Attach, makes it the attached client and reads its frames.
func (k *keeper) serve(raw net.Conn) {
	_ = raw.SetReadDeadline(time.Now().Add(keeperAttachLimit))
	first, err := readKeeperFrame(raw)
	attach := first.GetAttach()
	if err != nil || attach == nil || subtle.ConstantTimeCompare(attach.GetSecret(), k.secret) != 1 {
		_ = raw.Close()
		return
	}
	_ = raw.SetReadDeadline(time.Time{})
	conn := newKeeperConn(raw)

	// The inner runner's lock is never taken under the keeper's lock.
	session, idle, open := k.innerState()
	k.awaitPrevious()
	k.mu.Lock()
	previous := k.conn
	k.conn = conn
	// The filter's frames switch to the new runner together with the connection, so that a frame of
	// the previous runner counts for neither (issue 1876).
	k.filter.attach(attach.GetSecrets().GetSecrets(), attach.GetContinuesHandoff())
	k.dropReportsLocked(attach.GetReportsTaken())
	attached := &keeperv1.Attached{
		ProtocolVersion: keeperProtocolVersion, KeeperProgramSha256: k.program,
		AgentId: k.request.GetAgentId(), StartId: k.handoff.StartID, SessionId: session,
		Idle:         idle && len(k.tools) == 0 && k.guidance == nil,
		Commands:     k.attachedCommandsLocked(attach.GetReportsTaken()),
		OpenRequests: open,
	}
	conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attached{Attached: attached}})
	k.sent = k.left.clone()
	for _, report := range k.screenLocked(k.reports...) {
		conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Report{Report: report}})
	}
	for _, id := range k.toolOrder {
		frame := k.tools[id].frame
		// A replacement runner must not repeat an action on a live page.
		if frame.GetToolCall().GetRequest().GetBrowserTab() == nil {
			conn.push(frame)
		}
	}
	for _, id := range k.checkpointOrder {
		conn.push(k.checkpoints[id].frame)
	}
	if k.guidance != nil {
		conn.push(k.guidance.frame)
	}
	if k.gone != nil {
		conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_GroupGone{GroupGone: k.gone}})
	}
	if k.handed != nil {
		conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_HandedOver{HandedOver: k.handed}})
	}
	k.mu.Unlock()
	if previous != nil {
		previous.close()
	}
	k.wake()
	go conn.write()
	defer func() {
		conn.close()
		close(conn.read)
		k.mu.Lock()
		if k.conn == conn {
			k.conn = nil
		}
		k.mu.Unlock()
		k.wake()
	}()
	for {
		frame, err := readKeeperFrame(raw)
		if err != nil {
			return
		}
		switch f := frame.GetFrame().(type) {
		case *keeperv1.KeeperFrame_AgentCommand:
			k.command(f.AgentCommand)
		case *keeperv1.KeeperFrame_ReportsTaken:
			k.mu.Lock()
			k.dropReportsLocked(f.ReportsTaken.GetThroughSequence())
			k.mu.Unlock()
		case *keeperv1.KeeperFrame_ToolAnswer:
			k.answerTool(f.ToolAnswer)
		case *keeperv1.KeeperFrame_Instructions_:
			k.answerInstructions(f.Instructions_)
		case *keeperv1.KeeperFrame_FilterSecrets:
			k.mu.Lock()
			k.filter.addFrame(k.conn == conn, f.FilterSecrets.GetFrame(), f.FilterSecrets.GetSecrets())
			k.mu.Unlock()
		case *keeperv1.KeeperFrame_EndNow:
			k.endNow()
		case *keeperv1.KeeperFrame_HandOver:
			k.handOver()
		case *keeperv1.KeeperFrame_CheckpointPassed:
			k.passCheckpoint(f.CheckpointPassed)
		}
	}
}

// innerState reads the session's identifier, whether the agent is idle, and the numbers of the
// requests that wait in the session. The runner names those numbers in its inventory, so that the
// server keeps them open across the runner's restart (permissions design, "Where this part meets
// the other parts").
func (k *keeper) innerState() (*string, bool, []uint64) {
	if k.inner == nil {
		return nil, false, nil
	}
	r := k.inner
	// The hook channel of an interactive start holds its requests (native_gate.go). The runner's
	// map of hook channels is read before the runner's lock, which the socket's opening takes after it.
	hooks := r.hookStateOf(k.handoff.StartID)
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.leads[k.handoff.StartID]
	if l != nil && l.native != nil && hooks != nil {
		return nil, false, hooks.heldNumbers()
	}
	if l == nil || l.session == nil {
		return nil, false, nil
	}
	var session *string
	if id := l.session.id; id != "" {
		session = &id
	}
	idle := !l.preparing && l.endReason == 0 && (l.turn == nil || l.turn.finished || l.turn.report != nil)
	return session, idle, l.session.requests.heldNumbers()
}

// attachedCommandsLocked names the newest commands that fit into one Attached frame, as copies. A
// command's outcome is named only when the runner took every report before it: taken is the
// runner's last report. Otherwise the command is named as running, and the runner hands it again.
// The keeper then answers with CommandDone behind the reports that it pushes at the attach, so a
// result still follows the events before it.
func (k *keeper) attachedCommandsLocked(taken uint64) []*keeperv1.TakenCommand {
	size := 0
	first := len(k.commands)
	for first > 0 && size+proto.Size(k.commands[first-1])+8 <= keeperAttachedBudget {
		first--
		size += proto.Size(k.commands[first]) + 8
	}
	named := make([]*keeperv1.TakenCommand, 0, len(k.commands)-first)
	for _, command := range k.commands[first:] {
		copied := &keeperv1.TakenCommand{CommandId: command.GetCommandId()}
		if command.Outcome != nil && k.settledAt[command.GetCommandId()] <= taken {
			outcome := command.GetOutcome()
			copied.Outcome = &outcome
		}
		named = append(named, copied)
	}
	return named
}

// dropReportsLocked forgets the reports that a runner wrote into its buffer.
func (k *keeper) dropReportsLocked(through uint64) {
	dropped := 0
	for dropped < len(k.reports) && k.reports[dropped].GetSequence() <= through {
		k.reportBytes -= proto.Size(k.reports[dropped])
		k.leftLocked(k.reports[dropped])
		delete(k.screenLengths, k.reports[dropped].GetSequence())
		dropped++
	}
	if dropped == 0 {
		return
	}
	k.reports = append(k.reports[:0:0], k.reports[dropped:]...)
	close(k.space)
	k.space = make(chan struct{})
}

func (k *keeper) spaceAvailable() <-chan struct{} {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.space
}

// emit keeps one report of the session for a runner. The end of the session is not a report: the
// keeper retires its start and tells the runner that the group is gone.
func (k *keeper) emit(_ context.Context, event *linkv1.Event) (uint64, error) {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_AgentEnded:
		return k.emitEnd(event, report.AgentEnded.GetReason(), false)
	case *linkv1.Event_AgentStartFailed:
		return k.emitEnd(event, report.AgentStartFailed.GetReason(), true)
	}
	report := keeperReport(0, event)
	if report == nil {
		return 0, errRunnerReport
	}
	screened := false
	length := 0
	if output := report.GetThreadOutput(); output.GetText() != nil || output.GetToolOutput() != nil {
		screened, length = true, k.filter.takeLength()
	}
	size := proto.Size(report) + 8
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.reports) > 0 && k.reportBytes+size > keeperReportBytes {
		return 0, nil
	}
	k.sequence++
	report.Sequence = k.sequence
	if screened {
		// The piece names the frames of the attached client that screened it, under the lock that
		// changes the runner (issue 1876).
		report.SecretFrames = k.filter.framesHeld(length)
		if k.screenLengths == nil {
			k.screenLengths = make(map[uint64]int)
		}
		k.screenLengths[k.sequence] = length
	}
	k.requests = max(k.requests, event.GetRequestAsked().GetRequest())
	k.reports = append(k.reports, report)
	k.reportBytes += proto.Size(report)
	if k.conn != nil {
		for _, screened := range k.screenLocked(report) {
			k.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Report{Report: screened}})
		}
	}
	return k.sequence, nil
}

func (k *keeper) emitEnd(event *linkv1.Event, reason linkv1.AgentReportReason, before bool) (uint64, error) {
	number, err := k.inner.CommitRelease(event, func() (uint64, error) { return 1, nil })
	if err == nil && number != 0 {
		// The runner reads the guard's journal under its lease after hearing the end.
		// CommitRelease must finish writing and release that lease before we tell it.
		k.ended(reason, before, event.GetAgentStartFailed().GetErrorMessage())
	}
	return number, err
}

// ended tells the runner how the agent ended, after the proof that its group is gone. An adapter
// that exited after the keeper closed its input for a handover saved its session, and the keeper
// names it. Any other end after that close is a failed handover: the agent ends with "runner
// updated". An end that a runner or a signal asked for while the input was closed comes first: the
// agent was stopped, and no keeper resumes it.
func (k *keeper) ended(reason linkv1.AgentReportReason, before bool, message string) {
	k.mu.Lock()
	if k.gone != nil || k.handed != nil {
		// The keeper reports its agent's end once (issue 1882).
		k.mu.Unlock()
		return
	}
	closed, forced, session := k.inputClosed, k.forced, k.handSession
	stopped := k.ending && !forced
	k.mu.Unlock()
	switch {
	case closed && stopped:
		k.groupGone(reasonStopped, false, "")
	case closed && !forced && reason == reasonExited && session != "" && k.saveHandover(session) == nil:
		k.handedOver(session)
	case closed:
		k.groupGone(linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED, false, "")
	default:
		k.groupGone(reason, before, message)
	}
}

// saveHandover writes the handed session and the start's highest request number into its journal
// while the keeper still holds the lease. The keeper that resumes the session after a handover
// numbers its requests after it. A runner that stops before the keeper of the current build wrote
// its record finds the handed session in the journal, and the next runner reports the agent as
// "runner updated" (finding m2 of the second conformance review of full survival).
func (k *keeper) saveHandover(session string) error {
	k.mu.Lock()
	requests := k.requests
	k.mu.Unlock()
	record, err := readGuardJournal(k.handoff.JournalPath)
	if err != nil || record.StartID != k.handoff.StartID {
		return errGuardJournal
	}
	record.Requests = max(record.Requests, requests)
	record.HandedSession = session
	return writeGuardJournal(k.handoff.JournalPath, record)
}

// handedOver names the saved session to the runner. Like groupGone, it lets go of the lease first.
func (k *keeper) handedOver(session string) {
	closeGuardFiles(k.lease)
	k.mu.Lock()
	k.handed = &keeperv1.HandedOver{SessionId: session}
	if k.conn != nil {
		k.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_HandedOver{HandedOver: k.handed}})
	}
	k.mu.Unlock()
	k.wake()
}

// handOver ends the agent at its next idle moment with its session saved, so that a keeper of the
// runner's current build can resume the session. A second request changes nothing.
func (k *keeper) handOver() {
	k.mu.Lock()
	if k.handing || k.ending || k.gone != nil {
		k.mu.Unlock()
		return
	}
	k.handing = true
	k.mu.Unlock()
	go k.awaitHandover()
}

// awaitHandover waits until the agent is idle and closes the adapter's input. The adapter then saves
// its session and exits. An adapter that has not ended within the cleanup limit is stopped, and the
// handover fails.
func (k *keeper) awaitHandover() {
	ticker := time.NewTicker(guardPollInterval)
	defer ticker.Stop()
	for !k.closeWhenIdle() {
		k.mu.Lock()
		ending := k.ending || k.gone != nil
		k.mu.Unlock()
		if ending {
			return
		}
		select {
		case <-k.ctx.Done():
			return
		case <-ticker.C:
		}
	}
	timer := time.NewTimer(acpCleanupLimit)
	defer timer.Stop()
	select {
	case <-k.ctx.Done():
		return
	case <-timer.C:
	}
	k.mu.Lock()
	done := k.gone != nil || k.handed != nil
	k.forced = !done
	k.mu.Unlock()
	if !done {
		k.stopAgent()
	}
}

// closeWhenIdle closes the adapter's input when no turn runs, no message waits, and no command,
// tool call or question for the instructions is open. It reports whether it closed the input.
func (k *keeper) closeWhenIdle() bool {
	k.mu.Lock()
	busy := len(k.tools) != 0 || k.guidance != nil || k.inner == nil
	for _, taken := range k.commands {
		if taken.Outcome == nil {
			busy = true
			break
		}
	}
	k.mu.Unlock()
	if busy {
		return false
	}
	// The keeper's lock may be taken under the inner runner's lock, never the other way round.
	r := k.inner
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.leads[k.handoff.StartID]
	if l != nil && l.native != nil {
		// A native program closes its session with /exit when it waits for a prompt and no turn of
		// the keeper is open. It then exits, and the keeper names the session.
		native := l.native
		if l.process == nil || l.preparing || l.endReason != 0 || l.interrupted || !native.idleLocked() {
			return false
		}
		k.mu.Lock()
		k.handSession, k.inputClosed = native.id, true
		k.mu.Unlock()
		go native.close(k.ctx, acpCleanupLimit)
		return true
	}
	if l == nil || l.session == nil || l.process == nil || l.session.id == "" || l.preparing ||
		l.endReason != 0 || l.interrupted || l.turn != nil && !l.turn.finished && l.turn.report == nil ||
		len(l.session.messages.waiting) != 0 {
		return false
	}
	k.mu.Lock()
	k.handSession, k.inputClosed = l.session.id, true
	k.mu.Unlock()
	_ = l.process.Input.Close()
	return true
}

// groupGone records the end of the agent after the proof that its group is gone. The keeper lets
// go of the journal's lease first, so the runner can seal its own evidence at once.
func (k *keeper) groupGone(reason linkv1.AgentReportReason, before bool, message string) {
	closeGuardFiles(k.lease)
	k.mu.Lock()
	k.gone = &keeperv1.GroupGone{Reason: reason, BeforeStarted: before, ErrorMessage: message}
	if k.conn != nil {
		k.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_GroupGone{GroupGone: k.gone}})
	}
	k.mu.Unlock()
	k.wake()
}

// command runs one command of the agent once. A command that the keeper took before is answered
// with its outcome when it has one.
func (k *keeper) command(command *keeperv1.AgentCommand) {
	id := command.GetCommandId()
	k.mu.Lock()
	if taken := k.byCommand[id]; taken != nil {
		if taken.Outcome != nil && k.conn != nil {
			k.conn.push(commandDone(id, taken.GetOutcome()))
		}
		k.mu.Unlock()
		return
	}
	taken := &keeperv1.TakenCommand{CommandId: id}
	k.byCommand[id] = taken
	k.commands = append(k.commands, taken)
	k.mu.Unlock()

	cmd := &linkv1.Command{Id: id}
	switch c := command.GetCommand().(type) {
	case *keeperv1.AgentCommand_Prompt:
		cmd.Action = &linkv1.Command_Prompt{Prompt: c.Prompt}
	case *keeperv1.AgentCommand_Steer:
		cmd.Action = &linkv1.Command_Steer{Steer: c.Steer}
	case *keeperv1.AgentCommand_CancelTurn:
		cmd.Action = &linkv1.Command_CancelTurn{CancelTurn: c.CancelTurn}
	case *keeperv1.AgentCommand_StopAgent:
		cmd.Action = &linkv1.Command_StopAgent{StopAgent: c.StopAgent}
		k.mu.Lock()
		k.ending = true
		k.mu.Unlock()
	case *keeperv1.AgentCommand_AnswerRequest:
		cmd.Action = &linkv1.Command_AnswerRequest{AnswerRequest: c.AnswerRequest}
	case *keeperv1.AgentCommand_SetLevel:
		cmd.Action = &linkv1.Command_SetLevel{SetLevel: c.SetLevel}
	case *keeperv1.AgentCommand_SetChoices:
		cmd.Action = &linkv1.Command_SetChoices{SetChoices: c.SetChoices}
	case *keeperv1.AgentCommand_Compact:
		cmd.Action = &linkv1.Command_Compact{Compact: c.Compact}
	case *keeperv1.AgentCommand_CloseWhenIdle:
		cmd.Action = &linkv1.Command_CloseWhenIdle{CloseWhenIdle: c.CloseWhenIdle}
	}
	run, err := k.inner.Admit(cmd, nil)
	if err != nil || run == nil {
		k.settle(taken, actionFailed)
		return
	}
	go func() {
		outcome, _ := run(k.ctx)
		k.settle(taken, outcome)
	}()
}

func (k *keeper) settle(taken *keeperv1.TakenCommand, outcome linkv1.CommandOutcome) {
	k.mu.Lock()
	defer k.mu.Unlock()
	taken.Outcome = &outcome
	if k.settledAt == nil {
		k.settledAt = make(map[string]uint64)
	}
	k.settledAt[taken.GetCommandId()] = k.sequence
	if k.conn != nil {
		k.conn.push(commandDone(taken.GetCommandId(), outcome))
	}
}

func commandDone(id string, outcome linkv1.CommandOutcome) *keeperv1.KeeperFrame {
	return &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_CommandDone{
		CommandDone: &keeperv1.CommandDone{CommandId: id, Outcome: outcome},
	}}
}

// CallTool relays one call of the session's tools to the runner. The keeper holds the call while
// no runner is attached. A repeated try of the same call waits for the same answer.
func (k *keeper) CallTool(ctx context.Context, request *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	id := request.GetCallId()
	if !acpIdentifier(id, 128) {
		id = newToolCallID()
	}
	call := proto.Clone(request).(*linkv1.CallToolRequest)
	call.CallId = id
	frame := &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_ToolCall{
		ToolCall: &keeperv1.ToolCall{CallId: id, Request: call},
	}}
	// A frame above the limit would never reach a runner, so the call is refused at once, as the
	// link refuses a call larger than one of its messages. The agent reads the sentence.
	if proto.Size(frame) > keeperFrameLimit {
		return toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, errToolsTooLarge), nil
	}
	k.mu.Lock()
	if call.GetBrowserTab() != nil && k.conn == nil {
		k.mu.Unlock()
		return nil, errBrowserLost
	}
	wait := k.tools[id]
	if wait == nil {
		wait = &keeperWait[*keeperv1.ToolAnswer]{frame: frame, done: make(chan struct{})}
		k.tools[id] = wait
		k.toolOrder = append(k.toolOrder, id)
		if k.conn != nil {
			k.conn.push(wait.frame)
		}
	}
	k.mu.Unlock()
	select {
	case <-wait.done:
	case <-ctx.Done():
		k.forgetTool(id, wait)
		return nil, ctx.Err()
	}
	if response := wait.answer.GetResponse(); response != nil {
		return response, nil
	}
	return nil, connect.NewError(connect.CodeUnavailable, errToolsNoAnswer)
}

func (k *keeper) forgetTool(id string, wait *keeperWait[*keeperv1.ToolAnswer]) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.tools[id] == wait {
		delete(k.tools, id)
		for i, other := range k.toolOrder {
			if other == id {
				k.toolOrder = append(k.toolOrder[:i:i], k.toolOrder[i+1:]...)
				break
			}
		}
	}
}

func (k *keeper) answerTool(answer *keeperv1.ToolAnswer) {
	k.mu.Lock()
	wait := k.tools[answer.GetCallId()]
	k.mu.Unlock()
	if wait == nil {
		return
	}
	k.forgetTool(answer.GetCallId(), wait)
	wait.answer = answer
	close(wait.done)
}

// errKeeperEnding refuses the instructions of a start whose keeper ends its agent. The code is one
// that fetchInstructions does not try again.
var errKeeperEnding = connect.NewError(connect.CodeFailedPrecondition, errors.New("runner: the keeper ends its agent"))

// GetStartInstructions asks the runner for the start's instructions. The keeper holds the
// question while no runner is attached, until it ends its agent.
func (k *keeper) GetStartInstructions(ctx context.Context, _ *linkv1.GetStartInstructionsRequest) (*linkv1.GetStartInstructionsResponse, error) {
	k.mu.Lock()
	if k.ending {
		k.mu.Unlock()
		return nil, errKeeperEnding
	}
	wait := k.guidance
	if wait == nil {
		wait = &keeperWait[*keeperv1.Instructions]{
			frame: &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_GetInstructions{GetInstructions: &keeperv1.GetInstructions{}}},
			done:  make(chan struct{}),
		}
		k.guidance = wait
		if k.conn != nil {
			k.conn.push(wait.frame)
		}
	}
	k.mu.Unlock()
	select {
	case <-wait.done:
	case <-ctx.Done():
		k.mu.Lock()
		if k.guidance == wait {
			k.guidance = nil
		}
		k.mu.Unlock()
		return nil, ctx.Err()
	}
	if response := wait.answer.GetResponse(); response != nil {
		return response, nil
	}
	k.mu.Lock()
	ending := k.ending
	k.mu.Unlock()
	if ending {
		return nil, errKeeperEnding
	}
	return nil, connect.NewError(connect.CodeUnavailable, errInstructionsMissing)
}

// keeperCheckpoints are the checkpoints that only the keeper's agent supervisor reaches. The runner reaches
// the others of a kept start itself, so the keeper does not relay them twice.
var keeperCheckpoints = map[string]bool{
	"before-prompt-write": true, "before-startup-teardown": true, "stop-latched": true,
	"native-prompt-waits-for-editor": true, "native-steer-admitted": true,
}

var errKeeperCheckpoint = errors.New("runner: the runner refused a checkpoint of the keeper")

// innerCheckpoint returns the checkpoint of the keeper's agent supervisor: nil unless the runner runs with
// checkpoints.
func (k *keeper) innerCheckpoint() func(context.Context, string, string, string, uint64) error {
	if !k.handoff.Checkpoints {
		return nil
	}
	return k.checkpoint
}

// checkpoint relays one checkpoint of the keeper's agent supervisor to the runner and waits for its answer.
// The keeper holds the checkpoint while no runner is attached, as it holds a tool call.
func (k *keeper) checkpoint(ctx context.Context, name, agent, start string, number uint64) error {
	if !keeperCheckpoints[name] {
		return nil
	}
	k.mu.Lock()
	if k.checkpoints == nil {
		k.checkpoints = make(map[uint64]*keeperWait[*keeperv1.CheckpointPassed])
	}
	k.checkpointID++
	id := k.checkpointID
	wait := &keeperWait[*keeperv1.CheckpointPassed]{
		frame: &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Checkpoint{Checkpoint: &keeperv1.Checkpoint{
			Id: id, Name: name, AgentId: agent, StartId: start, Number: number,
		}}},
		done: make(chan struct{}),
	}
	k.checkpoints[id] = wait
	k.checkpointOrder = append(k.checkpointOrder, id)
	if k.conn != nil {
		k.conn.push(wait.frame)
	}
	k.mu.Unlock()
	select {
	case <-wait.done:
	case <-ctx.Done():
		k.forgetCheckpoint(id)
		return ctx.Err()
	case <-k.ctx.Done():
		k.forgetCheckpoint(id)
		return k.ctx.Err()
	}
	if wait.answer.GetRefused() {
		return errKeeperCheckpoint
	}
	return nil
}

// forgetCheckpoint removes a checkpoint, and reports the one it removed or nil.
func (k *keeper) forgetCheckpoint(id uint64) *keeperWait[*keeperv1.CheckpointPassed] {
	k.mu.Lock()
	defer k.mu.Unlock()
	wait := k.checkpoints[id]
	if wait == nil {
		return nil
	}
	delete(k.checkpoints, id)
	for i, other := range k.checkpointOrder {
		if other == id {
			k.checkpointOrder = append(k.checkpointOrder[:i:i], k.checkpointOrder[i+1:]...)
			break
		}
	}
	return wait
}

// passCheckpoint takes a runner's answer to a checkpoint. A second answer changes nothing.
func (k *keeper) passCheckpoint(passed *keeperv1.CheckpointPassed) {
	if wait := k.forgetCheckpoint(passed.GetId()); wait != nil {
		wait.answer = passed
		close(wait.done)
	}
}

func (k *keeper) answerInstructions(answer *keeperv1.Instructions) {
	k.mu.Lock()
	wait := k.guidance
	k.guidance = nil
	k.mu.Unlock()
	if wait != nil {
		wait.answer = answer
		close(wait.done)
	}
}

// keeperConn is one connection of the keeper protocol, on either side. Frames are written in the
// order of push by one writer.
type keeperConn struct {
	raw    net.Conn
	mu     sync.Mutex
	queue  []*keeperv1.KeeperFrame
	wake   chan struct{}
	closed chan struct{}
	once   sync.Once
	// read is closed once the keeper read the last frame of a runner. flushes are closed once every
	// frame before them was written.
	read    chan struct{}
	flushes []chan struct{}
}

func newKeeperConn(raw net.Conn) *keeperConn {
	return &keeperConn{raw: raw, wake: make(chan struct{}, 1), closed: make(chan struct{}), read: make(chan struct{})}
}

// push queues one frame. It never blocks.
func (c *keeperConn) push(frame *keeperv1.KeeperFrame) {
	c.mu.Lock()
	c.queue = append(c.queue, frame)
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// flush waits until every queued frame was written, or the connection closed.
func (c *keeperConn) flush() {
	if c.raw == nil {
		return
	}
	done := make(chan struct{})
	c.mu.Lock()
	c.flushes = append(c.flushes, done)
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	select {
	case <-done:
	case <-c.closed:
	}
}

// write writes the queued frames until the connection closes.
func (c *keeperConn) write() {
	defer c.close()
	for {
		c.mu.Lock()
		frames, flushes := c.queue, c.flushes
		c.queue, c.flushes = nil, nil
		c.mu.Unlock()
		for _, frame := range frames {
			err := writeKeeperFrame(c.raw, frame)
			if errors.Is(err, errKeeperFrame) {
				// A frame that cannot be encoded within the limit never went out. It is dropped, and
				// the connection keeps the frames behind it: one frame must never cut a keeper off
				// from its runner. Each sender bounds the frames that an agent's data can grow.
				continue
			}
			if err != nil {
				return
			}
		}
		for _, done := range flushes {
			close(done)
		}
		select {
		case <-c.wake:
		case <-c.closed:
			return
		}
	}
}

func (c *keeperConn) close() {
	c.once.Do(func() {
		close(c.closed)
		_ = c.raw.Close()
	})
}

func (c *keeperConn) done() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

// withRoots gives a reopened checkout the root commits that the runner read when it opened the
// folder, so that the keeper's start report carries them (issue 2033).
func withRoots(checkout *folders.Reserved, roots []string) *folders.Reserved {
	if checkout != nil {
		checkout.Roots = slices.Clone(roots)
	}
	return checkout
}
