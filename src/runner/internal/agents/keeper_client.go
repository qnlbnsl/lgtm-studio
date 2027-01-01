package agents

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

const (
	// keeperDialLimit bounds the connection to a keeper's socket.
	keeperDialLimit = 5 * time.Second
	// keeperEndLimit bounds the wait for a keeper to end its agent and let go of its lease.
	keeperEndLimit = acpCleanupLimit + 10*time.Second
	// keeperSecretsInterval is how often the client checks the filter's secrets for a change.
	keeperSecretsInterval = 5 * time.Second
	// keeperSecretsRoom bounds the encoded secrets of one frame. The rest of the frame's limit holds
	// the frame's own tags and lengths.
	keeperSecretsRoom = keeperFrameLimit - 16
	// keeperToolMargin is how much earlier than the keeper the client gives up a tool call, so that
	// its answer reaches the keeper while the keeper still waits.
	keeperToolMargin = 5 * time.Second
)

var (
	errKeeperLost = errors.New("runner: the keeper of the agent is gone")
	// errKeeperVersion is the error of an attach to a keeper of another protocol version. The client
	// sent it EndNow.
	errKeeperVersion = errors.New("runner: the keeper speaks another version of the keeper protocol")
)

const (
	reasonMachineRestarted = linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED
	reasonRunnerUpdated    = linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED
)

// keeperLink is the client's side of the connection to one keeper.
type keeperLink struct {
	conn     *keeperConn
	attached *keeperv1.Attached

	mu       sync.Mutex
	waits    map[string]chan linkv1.CommandOutcome
	outcomes map[string]linkv1.CommandOutcome
	// sent holds every secret that the client gave the keeper. The keeper's list only grows.
	sent map[string]struct{}
	// taken is the keeper's sequence of the last report that the client numbered. Only the reader
	// changes it.
	taken uint64
	gone  chan struct{}
	end   *keeperv1.GroupGone
	// tools counts the keeper's tool calls that wait for their answer. mu guards it.
	tools int

	// The handover after an update. Runner.mu guards these fields. older says that the keeper runs
	// another build of the client program. turnOpen says that a turn may run, from a sent message
	// until its TurnEnded. handover is made when the client asks the keeper to hand over, and is
	// closed once a keeper of the current build holds the session, or once the agent ends. Commands
	// of the agent wait for it. A keeper of the current build shares its predecessor's channel and is
	// resuming until its AgentStarted arrives. handed is the session that the keeper handed over.
	older    bool
	turnOpen bool
	handover chan struct{}
	resuming bool
	handed   *string
	// stopHanded says that a stop arrived before the keeper's held end or session was read. A session
	// that follows is not resumed.
	stopHanded bool
	// heldEnd says that the keeper had let go of the lease when this client attached it in its
	// recovery: its agent's group was gone, and the keeper held the end for a client.
	heldEnd bool
	// takenKey names the keeper in the link's store of taken reports, or is empty without one.
	takenKey string

	// frames holds the secrets of each frame that the client gave the keeper, frame 1 first. mu
	// guards it. A report names the last frame that the keeper had when it screened its text, so the
	// client knows which secrets the keeper lacked (issue 1876).
	frames [][]string
	// pieceGuard screens the pieces of each text together. Only the reader uses it.
	pieceGuard
	// held is the last frame of secrets that the keeper confirmed. backlog holds the frames that
	// arrived before a confirmation, and readErr is the end of the connection. Only the reader uses them.
	held    uint64
	backlog []*keeperv1.KeeperFrame
	readErr error
}

func newKeeperLink(conn *keeperConn, attached *keeperv1.Attached, taken uint64) *keeperLink {
	link := &keeperLink{
		conn: conn, attached: attached, taken: taken, gone: make(chan struct{}), turnOpen: !attached.GetIdle(),
		waits: make(map[string]chan linkv1.CommandOutcome), outcomes: make(map[string]linkv1.CommandOutcome),
	}
	for _, command := range attached.GetCommands() {
		if command.Outcome != nil {
			link.outcomes[command.GetCommandId()] = command.GetOutcome()
		}
	}
	return link
}

// send hands one command to the keeper and returns the channel of its outcome. A command that the
// keeper named with an outcome when the client attached is answered with it at once: the keeper
// names an outcome only when this client took every report before it.
func (k *keeperLink) send(command *keeperv1.AgentCommand) <-chan linkv1.CommandOutcome {
	answer := make(chan linkv1.CommandOutcome, 1)
	k.mu.Lock()
	defer k.mu.Unlock()
	if outcome, ok := k.outcomes[command.GetCommandId()]; ok {
		answer <- outcome
		return answer
	}
	k.waits[command.GetCommandId()] = answer
	k.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_AgentCommand{AgentCommand: command}})
	return answer
}

func (k *keeperLink) settle(done *keeperv1.CommandDone) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.outcomes[done.GetCommandId()] = done.GetOutcome()
	if answer := k.waits[done.GetCommandId()]; answer != nil {
		delete(k.waits, done.GetCommandId())
		answer <- done.GetOutcome()
	}
}

// took reports whether the keeper took a command: it named the command when the client attached,
// or this client handed the command to it. Such a command is answered with the keeper's outcome.
func (k *keeperLink) took(id string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, answered := k.outcomes[id]; answered {
		return true
	}
	if _, waiting := k.waits[id]; waiting {
		return true
	}
	for _, command := range k.attached.GetCommands() {
		if command.GetCommandId() == id {
			return true
		}
	}
	return false
}

// endNow asks the keeper to end the agent at once.
func (k *keeperLink) endNow() {
	k.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_EndNow{EndNow: &keeperv1.EndNow{}}})
}

// quiet reports whether no command and no tool call of the keeper waits for an answer.
func (k *keeperLink) quiet() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.waits) == 0 && k.tools == 0
}

// waitHandover returns the channel that a command waits for while a handover runs, or nil.
// Runner.mu is held.
func (k *keeperLink) waitHandover() <-chan struct{} {
	if k.handover == nil {
		return nil
	}
	select {
	case <-k.handover:
		return nil
	default:
		return k.handover
	}
}

// endHandover lets the commands that wait for a handover go on. Runner.mu is held.
func (k *keeperLink) endHandover() {
	if wait := k.waitHandover(); wait != nil {
		close(k.handover)
	}
}

// alive reports whether the keeper is attached and its agent's group is not gone.
func (k *keeperLink) alive() bool {
	select {
	case <-k.gone:
		return false
	default:
		return !k.conn.done()
	}
}

// keeps reports whether the keeper keeps the agent when the client stops. That is so while the
// keeper is attached, and also after the client's reader left the connection because the client
// stops, as long as no end was asked for and the keeper did not report the group gone. Runner.mu
// is held.
func (k *keeperLink) keeps(l *lead) bool {
	select {
	case <-k.gone:
		return false
	default:
		return !k.conn.done() || l.endReason == 0
	}
}

// unsent returns the secrets that the client has not given the keeper yet, and records them as
// given.
func (k *keeperLink) unsent(secrets []string) [][]byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.unsentLocked(secrets)
}

func (k *keeperLink) unsentLocked(secrets []string) [][]byte {
	var values [][]byte
	for _, secret := range secrets {
		if _, ok := k.sent[secret]; ok {
			continue
		}
		if k.sent == nil {
			k.sent = make(map[string]struct{})
		}
		k.sent[secret] = struct{}{}
		values = append(values, []byte(secret))
	}
	return values
}

// sendSecrets gives the keeper the filter's secrets that it does not have yet, in as many frames
// as they need (issue 1868).
func (k *keeperLink) sendSecrets(secrets []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.pushFramesLocked(secretChunks(k.unsentLocked(secrets), keeperSecretsRoom))
}

// shareSecrets gives the keeper the secrets that it lacks and waits until it confirms them. When this
// runner stops between two pieces of a secret, the keeper then masks the rest for the next runner. The
// frames that arrive before the confirmation wait. Without a confirmation, no masked piece leaves.
func (k *keeperLink) shareSecrets(secrets []string) {
	k.sendSecrets(secrets)
	k.mu.Lock()
	need := uint64(len(k.frames))
	k.mu.Unlock()
	for k.held < need && k.readErr == nil {
		if frame := k.read(); frame != nil {
			k.backlog = append(k.backlog, frame)
		}
	}
	k.unsure = k.held < need
}

// read reads one frame from the connection. A confirmation and the end of the connection give nil.
func (k *keeperLink) read() *keeperv1.KeeperFrame {
	frame, err := readKeeperFrame(k.conn.raw)
	if err != nil {
		k.readErr = err
		return nil
	}
	if held := frame.GetSecretsHeld(); held != nil {
		k.held = max(k.held, held.GetFrame())
		return nil
	}
	return frame
}

// next returns the keeper's next frame, or nil at the end of the connection.
func (k *keeperLink) next() *keeperv1.KeeperFrame {
	for len(k.backlog) == 0 {
		if k.readErr != nil {
			return nil
		}
		if frame := k.read(); frame != nil {
			return frame
		}
	}
	frame := k.backlog[0]
	k.backlog = k.backlog[1:]
	return frame
}

// pushFramesLocked numbers frames of secrets in the order that they travel. k.mu is held.
func (k *keeperLink) pushFramesLocked(chunks [][][]byte) {
	for _, chunk := range chunks {
		k.recordFrameLocked(chunk)
		k.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_FilterSecrets{
			FilterSecrets: &keeperv1.FilterSecrets{Secrets: chunk, Frame: uint64(len(k.frames))},
		}})
	}
}

func (k *keeperLink) recordFrameLocked(chunk [][]byte) {
	frame := make([]string, len(chunk))
	for i, secret := range chunk {
		frame[i] = string(secret)
	}
	k.frames = append(k.frames, frame)
}

// secretChunks splits secrets into lists whose FilterSecrets each encode in at most room bytes.
// A secret that cannot fit in one frame is left out: no sign-in value comes near that size, and
// the link's final check still refuses a report that holds it.
func secretChunks(secrets [][]byte, room int) [][][]byte {
	var chunks [][][]byte
	var chunk [][]byte
	size := 0
	for _, secret := range secrets {
		entry := protowire.SizeTag(1) + protowire.SizeBytes(len(secret))
		if entry > room {
			continue
		}
		if size+entry > room && len(chunk) > 0 {
			chunks = append(chunks, chunk)
			chunk, size = nil, 0
		}
		chunk = append(chunk, secret)
		size += entry
	}
	if len(chunk) > 0 {
		chunks = append(chunks, chunk)
	}
	return chunks
}

// filterSecrets reads the filter's secrets, sorted and without repeats.
func (r *Runner) filterSecrets() []string {
	var values []string
	if r.opts.Secrets != nil {
		values = slices.Clone(r.opts.Secrets())
	}
	values = slices.DeleteFunc(values, func(value string) bool { return value == "" })
	slices.Sort(values)
	return slices.Compact(values)
}

// refreshKeeperSecrets gives every attached keeper the filter's secrets whenever they change.
func (r *Runner) refreshKeeperSecrets() {
	ticker := time.NewTicker(keeperSecretsInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-r.opts.SecretsChanged:
		case <-ticker.C:
		}
		secrets := r.filterSecrets()
		r.mu.Lock()
		for _, l := range r.leads {
			if l.keeper != nil {
				l.keeper.sendSecrets(secrets)
			}
		}
		r.mu.Unlock()
	}
}

// keeperDir is the folder of a start's keeper: its socket, and the state of the runner inside it.
// The name is short, because the path of a socket is limited to about a hundred bytes.
func (r *Runner) keeperDir(start string) string {
	return filepath.Join(r.dir, fmt.Sprintf("k%x", sha256.Sum256([]byte(start)))[:13])
}

// takenPath is the file that holds the keeper's sequence of the last report that the client took.
func (r *Runner) takenPath(start string) string {
	return strings.TrimSuffix(r.journalPath(start), ".json") + ".taken"
}

// readTaken returns the keeper's sequence of the last report that the client numbered for the
// keeper of a record. The link's history file holds it in the same write as the report. The file
// beside the journal follows it, and it alone serves a runner without the link's store.
func (r *Runner) readTaken(record guardJournal) uint64 {
	var taken uint64
	if data, err := os.ReadFile(r.takenPath(record.StartID)); err == nil {
		if value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil {
			taken = value
		}
	}
	if r.opts.KeeperTaken != nil && record.KeeperSecret != "" {
		if stored, err := r.opts.KeeperTaken.KeeperTaken(keeperTakenKey(record)); err == nil {
			taken = max(taken, stored)
		}
	}
	return taken
}

// KeeperTakenStore keeps, for each keeper, the keeper's sequence of the last report that the
// client numbered. The link's store writes it in the same write as the report, which carries it in
// its context (KeeperTakenOf). A client that dies between the report and any later write therefore
// never takes a report twice.
type KeeperTakenStore interface {
	// KeeperTaken returns the sequence stored under a keeper's key, or 0.
	KeeperTaken(key string) (uint64, error)
	// ForgetKeeperTaken removes a keeper's sequence after its start's release.
	ForgetKeeperTaken(key string) error
}

type keeperTakenContext struct{}

// keeperTakenMark names the keeper's report that an event of a kept start numbers.
type keeperTakenMark struct {
	key      string
	sequence uint64
}

// WithKeeperTaken marks the context of an event that numbers the report of a keeper: the keeper's
// key and the report's sequence.
func WithKeeperTaken(ctx context.Context, key string, sequence uint64) context.Context {
	return context.WithValue(ctx, keeperTakenContext{}, keeperTakenMark{key: key, sequence: sequence})
}

// KeeperTakenOf returns the keeper's key and the sequence of the report that an event numbers,
// when the event is a report of a keeper.
func KeeperTakenOf(ctx context.Context) (string, uint64, bool) {
	mark, ok := ctx.Value(keeperTakenContext{}).(keeperTakenMark)
	return mark.key, mark.sequence, ok && mark.key != ""
}

// keeperTakenKey names one keeper of a start: a keeper of the current build after a handover
// numbers its reports from one, under a key of its own.
func keeperTakenKey(record guardJournal) string {
	sum := sha256.Sum256([]byte("keeper-taken\x00" + record.StartID + "\x00" + record.KeeperSecret))
	return hex.EncodeToString(sum[:16])
}

func (r *Runner) writeTaken(start string, taken uint64) error {
	path := r.takenPath(start)
	return state.WriteAtomic(filepath.Dir(path), filepath.Base(path), []byte(strconv.FormatUint(taken, 10)))
}

// startPath is the file that holds the encoded StartAgent of a start that runs in a keeper.
func (r *Runner) startPath(start string) string {
	return strings.TrimSuffix(r.journalPath(start), ".json") + ".start"
}

func (r *Runner) writeStartRequest(start string, encoded []byte) error {
	path := r.startPath(start)
	return state.WriteAtomic(filepath.Dir(path), filepath.Base(path), encoded)
}

func (r *Runner) readStartRequest(start string) (*linkv1.StartAgent, error) {
	file, err := openGuardPrivateFile(r.startPath(start), os.O_RDONLY)
	if err != nil {
		return nil, errGuardJournal
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, keeperHandoffLimit+1))
	request := &linkv1.StartAgent{}
	if err != nil || len(data) > keeperHandoffLimit || proto.Unmarshal(data, request) != nil {
		return nil, errGuardJournal
	}
	return request, nil
}

// bootChanged reports whether a record names a boot of the machine other than the current one.
// Every process of such a record ended with a restart of the machine.
func bootChanged(record guardJournal) bool {
	recorded := record.KeeperBoot
	if recorded == "" {
		recorded = record.BootIdentity
	}
	if recorded == "" {
		recorded = record.PendingBoot
	}
	if recorded == "" {
		return false
	}
	boot, err := nativeGuardBoot()
	return err == nil && boot != recorded
}

// recoveryEvidence names the end of a start that the recovery found without a release. ended is
// the reason that the attach decided, or zero. A start whose record names an earlier boot ended
// with a restart of the machine. A start of a keeper whose AgentStarted no client took ended
// before it started. A handover that no keeper of the current build took over ended with "client
// updated". "Client updated" is always reported as AgentEnded, as the design and the server's
// inbox have it, and the server fails a lead that had not started as before its start (finding m1
// of the conformance review of full survival).
func (r *Runner) recoveryEvidence(record guardJournal, ended linkv1.AgentReportReason) releaseEvidence {
	if ended == 0 && record.MemoryLimit {
		ended = linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT
	}
	if ended == 0 && bootChanged(record) {
		ended = reasonMachineRestarted
	}
	if ended == 0 && record.handoverInterrupted() {
		ended = reasonRunnerUpdated
	}
	if ended == 0 {
		return releaseEvidence{Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED}
	}
	if ended == reasonRunnerUpdated {
		return releaseEvidence{Reason: ended}
	}
	// A start whose record is still pending launched no process, so it had not started. A
	// handover's start had (finding m2 of the conformance review of full survival).
	unstarted := record.kept() && r.readTaken(record) == 0 || record.pendingWithoutLaunch()
	return releaseEvidence{Reason: ended, BeforeStart: unstarted && !record.Handover}
}

// keeperInnerJournal is the journal of the guard that a keeper's runner started.
func keeperInnerJournal(record guardJournal) string {
	return filepath.Join(record.KeeperDir, "runner", fmt.Sprintf("%x.json", sha256.Sum256([]byte(record.StartID))))
}

// recoverKeptUnderLease proves the agent of a kept start gone. The caller holds the start's lease,
// so the keeper has let go of it: it ended, or it ended its agent first. The journal of the guard
// that the keeper's runner started decides.
func recoverKeptUnderLease(ctx context.Context, path string, lease *os.File, record guardJournal) error {
	if record.GroupGone {
		if state.SyncDir(filepath.Dir(path)) != nil {
			return errGuardJournal
		}
		return nil
	}
	if !filepath.IsAbs(record.KeeperDir) || filepath.Clean(record.KeeperDir) != record.KeeperDir ||
		filepath.Dir(record.KeeperDir) != filepath.Dir(path) {
		return errGuardJournal
	}
	inner := keeperInnerJournal(record)
	if _, err := os.Lstat(inner); err == nil {
		if err := recoverGuard(ctx, inner, nil); err != nil {
			return err
		}
		proof, err := readGuardJournal(inner)
		if err != nil {
			return errGuardJournal
		}
		record.MemoryLimit = proof.MemoryLimit
	} else if !errors.Is(err, os.ErrNotExist) {
		return errGuardJournal
	}
	// No journal of a guard means that the keeper's runner never prepared a launch.
	if !validGuardLease(path, lease) {
		return errGuardJournal
	}
	record.GroupGone = true
	return writeGuardJournal(path, record)
}

// keeperLogLimit is the size above which the next keeper's start moves the keepers' log aside to
// the same name with ".1", which replaces the earlier one.
const keeperLogLimit = 1 << 20

// keeperLogRotation orders the moves of the keepers' log of the starts of one client.
var keeperLogRotation sync.Mutex

// openKeeperLog opens the keepers' log at path for appending. It returns nil when path is empty or
// does not name a regular file that this client can open, and the keeper then writes to the null
// device.
func openKeeperLog(path string) *os.File {
	if path == "" {
		return nil
	}
	keeperLogRotation.Lock()
	defer keeperLogRotation.Unlock()
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() > keeperLogLimit {
		_ = os.Rename(path, path+".1")
	}
	file, err := platform.Open(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil
	}
	return file
}

func (r *Runner) attachKeeper(ctx context.Context, record guardJournal) (*keeperLink, error) {
	return r.attachKeeperAfter(ctx, record, nil, false)
}

// attachKeeperAfter attaches a keeper. The client that started the keeper continues the numbering
// of the secrets of its handoff, which are its frame 1 (issue 1876).
func (r *Runner) attachKeeperAfter(ctx context.Context, record guardJournal, handoff []string, continues bool) (*keeperLink, error) {
	secret, err := hex.DecodeString(record.KeeperSecret)
	if err != nil || len(secret) != keeperSecretBytes {
		return nil, errGuardJournal
	}
	dialCtx, cancel := context.WithTimeout(ctx, keeperDialLimit)
	defer cancel()
	var dialer net.Dialer
	if !validKeeperSocketDir(filepath.Dir(record.KeeperSocket)) || filepath.Base(record.KeeperSocket) != keeperSocketName {
		return nil, errGuardJournal
	}
	raw, err := dialer.DialContext(dialCtx, "unix", record.KeeperSocket)
	if err != nil {
		return nil, fmt.Errorf("%w: dial the keeper socket: %v", errKeeperLost, err)
	}
	taken := r.readTaken(record)
	attach := &keeperv1.Attach{
		ProtocolVersion: keeperProtocolVersion, Secret: secret, RunnerRunId: r.opts.RunID,
		RunnerProgramSha256: r.program(), ReportsTaken: taken, ContinuesHandoff: continues,
	}
	attachFrame := uint64(1)
	if continues {
		attachFrame = 2
	}
	// The Attach carries as many secrets as fit beside it, and FilterSecrets frames carry the rest
	// right after it (issue 1868).
	var secrets []string
	var rest [][][]byte
	if r.opts.Secrets != nil {
		secrets = r.filterSecrets()
		values := make([][]byte, len(secrets))
		for i, value := range secrets {
			values[i] = []byte(value)
		}
		frame := &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attach{Attach: attach}}
		room := keeperSecretsRoom - proto.Size(frame) - protowire.SizeTag(2) - protowire.SizeVarint(attachFrame)
		// The Attach carries the longest front of the list that fits, so that the frames after it
		// carry exactly the rest. A secret that fits a whole frame but not the room beside the Attach
		// goes in the first frame after it (finding m2 of the review of the client of 2026-12-02).
		taken, size := 0, 0
		for _, value := range values {
			entry := protowire.SizeTag(1) + protowire.SizeBytes(len(value))
			if size+entry > room {
				break
			}
			taken, size = taken+1, size+entry
		}
		attach.Secrets = &keeperv1.FilterSecrets{Frame: attachFrame}
		if taken > 0 {
			attach.Secrets.Secrets = values[:taken]
		}
		rest = secretChunks(values[taken:], keeperSecretsRoom)
	}
	_ = raw.SetDeadline(time.Now().Add(keeperAttachLimit))
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Now()) })
	defer stop()
	if err := writeKeeperFrame(raw, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attach{Attach: attach}}); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("%w: send the keeper attach: %v", errKeeperLost, err)
	}
	first, err := readKeeperFrame(raw)
	attached := first.GetAttached()
	if err == nil && attached != nil && attached.GetProtocolVersion() != keeperProtocolVersion {
		// Only the version and EndNow are the same in every version of the protocol. The keeper ends
		// its agent at once, as a stop does.
		_ = writeKeeperFrame(raw, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_EndNow{EndNow: &keeperv1.EndNow{}}})
		_ = raw.Close()
		return nil, errKeeperVersion
	}
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("%w: read the keeper attach reply: %v", errKeeperLost, err)
	}
	if attached == nil ||
		attached.GetAgentId() != record.AgentID || attached.GetStartId() != record.StartID {
		_ = raw.Close()
		return nil, fmt.Errorf("%w: the attach reply did not match the prepared agent", errKeeperLost)
	}
	_ = raw.SetDeadline(time.Time{})
	link := newKeeperLink(newKeeperConn(raw), attached, taken)
	link.mu.Lock()
	link.unsentLocked(secrets)
	if continues {
		link.recordFrameLocked(stringBytes(handoff))
	}
	link.recordFrameLocked(attach.GetSecrets().GetSecrets())
	link.held = uint64(len(link.frames))
	link.pushFramesLocked(rest)
	link.mu.Unlock()
	if r.opts.KeeperTaken != nil {
		link.takenKey = keeperTakenKey(record)
	}
	go link.conn.write()
	return link, nil
}

// program returns the SHA-256 of the program that this client starts its keepers with, read once.
// It is the client's own program, unless the options name another helper.
func (r *Runner) program() []byte {
	r.programOnce.Do(func() {
		if r.opts.HelperExecutable == "" {
			r.programSum = programSHA256()
			return
		}
		r.programSum = fileSHA256(r.opts.HelperExecutable)
	})
	return r.programSum
}

// olderKeeper reports whether a keeper runs another build than the keepers that this client starts.
// A hash that cannot be read decides nothing.
func (r *Runner) olderKeeper(attached *keeperv1.Attached) bool {
	own, theirs := r.program(), attached.GetKeeperProgramSha256()
	return len(own) != 0 && len(theirs) != 0 && !bytes.Equal(own, theirs)
}

// runKeeperStart starts a prepared start in a keeper, and waits until its AgentStarted is numbered
// or its group is gone.
func (r *Runner) runKeeperStart(ctx, setupCtx context.Context, l *lead, request *linkv1.StartAgent, development devenv.Selection) (linkv1.CommandOutcome, error) {
	launch, err := r.resolveLaunch(setupCtx, l, request, development)
	if err != nil {
		return r.finishStartupFailure(ctx, l, err)
	}
	if err := r.checkpoint(setupCtx, "before-guard-spawn", l, 0); err != nil {
		return r.finishStartup(ctx, l, startupReason(err))
	}
	r.mu.Lock()
	if l.endReason != 0 || l.interrupted || r.closing {
		r.mu.Unlock()
		return r.finishStartup(ctx, l, reasonOther)
	}
	spawnCtx, cancelSpawn := context.WithCancel(setupCtx)
	l.spawnAttempted, l.spawnCancel = true, cancelSpawn
	r.mu.Unlock()
	link, err := r.spawnKeeper(spawnCtx, l, request, launch)
	cancelSpawn()
	r.mu.Lock()
	l.spawnCancel = nil
	if err == nil {
		l.keeper = link
		if l.endReason != 0 || l.interrupted {
			link.endNow()
		}
		r.workers.Go(func() { r.readKeeper(l, link) })
	}
	r.mu.Unlock()
	if err != nil {
		return r.finishStartup(ctx, l, startupReason(err))
	}
	// A client that stops leaves the agent to its keeper (issue 1871). The command's context can end
	// before the runner's own.
	if err := r.checkpoint(ctx, "after-guard-spawn", l, 0); err != nil && ctx.Err() == nil && r.ctx.Err() == nil {
		r.mu.Lock()
		r.signalEndLocked(l, reasonOther, true)
		r.mu.Unlock()
	}
	select {
	case <-l.startNumber:
		return actionDone, nil
	case <-link.gone:
	case <-l.startAbort:
	case <-ctx.Done():
		return actionFailed, ctx.Err()
	}
	job, err := r.leadRelease(ctx, l)
	if err != nil {
		return actionFailed, err
	}
	r.mu.Lock()
	outcome := l.unstartedOutcomeLocked()
	r.mu.Unlock()
	return outcome, waitRelease(ctx, job)
}

// resolveLaunch resolves the pinned adapter of a start. The description installs adapters.
func (r *Runner) resolveLaunch(ctx context.Context, l *lead, request *linkv1.StartAgent, development ...devenv.Selection) (adapterLaunch, error) {
	var launch adapterLaunch
	var err error
	switch {
	case r.opts.Launch != nil:
		launch, err = r.opts.Launch(ctx, l.id, request)
	case r.resolver(request.GetHarness()) != nil:
		launch, err = r.resolver(request.GetHarness())(ctx, false)
	default:
		err = errGuardAdapter
	}
	if err == nil && launch.Harness != "" && launch.Harness != request.GetHarness() {
		err = errGuardAdapter
	}
	if err != nil {
		return adapterLaunch{}, errGuardAdapter
	}
	if request.GetHarness() == antigravityHarness {
		launch.Harness = antigravityHarness
		// A caller-provided launch is the stand-in path. The pinned resolver supplies its own evidence.
		if r.opts.Launch != nil {
			launch.AntigravityToolsVerified = true
		}
		if request.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED && !launch.AntigravityToolsVerified {
			return adapterLaunch{}, errAntigravityToolsUnavailable
		}
	}
	// The keeper's launch carries the start's harness folder and sign-in (harness_home.go).
	if launch, err = r.signInLaunch(ctx, l, request, launch); err != nil {
		return adapterLaunch{}, err
	}
	// And its sandbox, or the refusal of a machine without isolation (stage 2, part 12, rule 37).
	if r.opts.Isolation == nil && !request.GetGlobalChat() {
		return launch, nil
	}
	r.mu.Lock()
	checkout := l.checkout
	r.mu.Unlock()
	if checkout == nil {
		return adapterLaunch{}, errGuardAdapter
	}
	return r.opts.Isolation.startLaunch(launch, l.id, checkout.Path, "", request, launchDevelopment{ctx, development})
}

// readKeeper reads the frames of one keeper until its connection closes.
func (r *Runner) readKeeper(l *lead, link *keeperLink) {
	defer link.conn.close()
	// failed says that the link refused a report of the keeper while the client runs. The client
	// then ended the agent with EndNow, and it reads on, so that EndNow goes out and the keeper's
	// GroupGone starts the release. It confirms no further report (finding M1 of the second review
	// of the keeper, issue 1872).
	failed := false
	for {
		frame := link.next()
		if frame == nil {
			r.mu.Lock()
			handed, closing := link.handed != nil, r.closing
			r.mu.Unlock()
			// A runner that stops leaves the waiting reports to the keeper. A lost keeper sends no more.
			if !failed && !closing && r.ctx.Err() == nil {
				r.takeWaiting(l, link)
			}
			if handed {
				// The keeper ended after the client took its handover.
				link.conn.close()
				r.resumeHandover(l, link)
				return
			}
			r.keeperLost(l, link)
			return
		}
		switch frame.GetFrame().(type) {
		case *keeperv1.KeeperFrame_CommandDone, *keeperv1.KeeperFrame_GroupGone, *keeperv1.KeeperFrame_HandedOver:
			// These follow the reports before them.
			if !failed && !r.takeWaiting(l, link) {
				if r.ctx.Err() != nil {
					return
				}
				failed = true
			}
		}
		switch f := frame.GetFrame().(type) {
		case *keeperv1.KeeperFrame_Report:
			if failed {
				continue
			}
			if !r.takeReport(l, link, f.Report) {
				if r.ctx.Err() != nil {
					// The client stops. The keeper keeps the agent for the next client.
					return
				}
				failed = true
			}
		case *keeperv1.KeeperFrame_CommandDone:
			link.settle(f.CommandDone)
			r.mu.Lock()
			r.handOverLocked(l, link)
			r.mu.Unlock()
		case *keeperv1.KeeperFrame_ToolCall:
			link.mu.Lock()
			link.tools++
			link.mu.Unlock()
			r.workers.Go(func() { r.answerKeeperTool(l, link, f.ToolCall) })
		case *keeperv1.KeeperFrame_GetInstructions:
			r.workers.Go(func() { r.answerKeeperInstructions(l, link) })
		case *keeperv1.KeeperFrame_GroupGone:
			r.keeperGone(l, link, f.GroupGone)
		case *keeperv1.KeeperFrame_HandedOver:
			r.handedOver(l, link, f.HandedOver)
		case *keeperv1.KeeperFrame_Checkpoint:
			r.workers.Go(func() { r.passKeeperCheckpoint(l, link, f.Checkpoint) })
		}
	}
}

// passKeeperCheckpoint gives a checkpoint of the keeper's runner to the client's own checkpoint,
// and answers the keeper once it returns. A checkpoint that names another start is refused.
func (r *Runner) passKeeperCheckpoint(l *lead, link *keeperLink, checkpoint *keeperv1.Checkpoint) {
	r.mu.Lock()
	agent, start := l.agent, l.id
	r.mu.Unlock()
	refused := checkpoint.GetAgentId() != agent || checkpoint.GetStartId() != start
	if !refused && r.opts.Checkpoint != nil {
		refused = r.opts.Checkpoint(r.ctx, checkpoint.GetName(), agent, start, checkpoint.GetNumber()) != nil
	}
	link.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_CheckpointPassed{
		CheckpointPassed: &keeperv1.CheckpointPassed{Id: checkpoint.GetId(), Refused: refused},
	}})
}

// takeReport numbers one report of the keeper with the client's run, and then records and confirms
// the keeper's sequence. It reports false when the client stops.
//
// A report whose text could end inside a secret that the keeper lacked waits for the next one (keeper_pieces.go).
func (r *Runner) takeReport(l *lead, link *keeperLink, report *keeperv1.Report) bool {
	if report.GetSequence() <= link.taken || len(link.waiting) > 0 && report.GetSequence() <= link.waiting[len(link.waiting)-1].report.GetSequence() {
		return true
	}
	var secrets []string
	if waitingReport(report).text != nil || len(link.waiting) > 0 {
		secrets = r.filterSecrets()
		if len(link.staleSecrets(report.GetSecretFrames(), secrets)) > 0 {
			link.shareSecrets(secrets)
		}
	}
	return r.takeScreened(l, link, link.screen(report, secrets))
}

// takeWaiting takes the reports that still wait, before something that no later report can follow.
func (r *Runner) takeWaiting(l *lead, link *keeperLink) bool {
	if len(link.waiting) == 0 {
		return true
	}
	secrets := r.filterSecrets()
	link.shareSecrets(secrets)
	return r.takeScreened(l, link, link.release(link.stale(secrets), true))
}

func (r *Runner) takeScreened(l *lead, link *keeperLink, reports []*keeperv1.Report) bool {
	for _, report := range reports {
		if !r.takeOne(l, link, report) {
			return false
		}
	}
	return true
}

func (r *Runner) takeOne(l *lead, link *keeperLink, report *keeperv1.Report) bool {
	r.mu.Lock()
	run, resuming := l.run, link.resuming
	r.mu.Unlock()
	event := keeperEvent(report, run)
	keepCheckoutOnClose(r, l, event)
	if resuming && event.GetAgentStarted() != nil {
		// A keeper of the current build resumed the session of a handover. The start is the same, so
		// nothing is reported, and the commands that waited go on.
		r.mu.Lock()
		link.resuming = false
		link.endHandover()
		r.mu.Unlock()
		event = nil
	}
	if event != nil {
		event.HappenedAt = timestamppb.Now()
		var err error
		mark := keeperTakenMark{key: link.takenKey, sequence: report.GetSequence()}
		if event.GetAgentStarted() != nil {
			err = r.takeStarted(l, event, mark)
		} else if _, err = r.emitTaken(l, event, mark); errors.Is(err, ErrStaleOutputScreening) {
			// The keeper screened the report with an older list of secrets (issue 1867). The keeper
			// gets the current list at once, and the report is screened again with it.
			secrets := r.filterSecrets()
			link.sendSecrets(secrets)
			if rescreenReport(event, secrets) {
				_, err = r.emitTaken(l, event, mark)
			}
		}
		if err == nil && event.GetAgentStarted() == nil {
			if text := event.GetThreadOutput().GetText(); text != nil {
				l.textTaken += uint64(len(text.GetText()))
				err = r.checkpoint(r.ctx, "output-accepted", l, l.textTaken)
			}
		}
		if err != nil {
			// A report given up because the agent ends is no fault of the client: the end that was
			// asked for goes on.
			if r.ctx.Err() == nil && !errors.Is(err, errUnscreenedAtEnd) {
				r.mu.Lock()
				r.fault = err
				r.signalEndLocked(l, reasonOther, true)
				r.mu.Unlock()
			}
			return false
		}
	}
	link.taken = report.GetSequence()
	if err := r.writeTaken(l.id, link.taken); err != nil {
		r.mu.Lock()
		r.fault = err
		r.mu.Unlock()
	}
	link.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_ReportsTaken{
		ReportsTaken: &keeperv1.ReportsTaken{ThroughSequence: link.taken},
	}})
	if event.GetTurnEnded() != nil {
		r.mu.Lock()
		link.turnOpen = false
		r.handOverLocked(l, link)
		r.mu.Unlock()
	}
	return true
}

// errUnscreenedAtEnd says that a keeper's report waited for the screening source while its agent
// ends, and was given up.
var errUnscreenedAtEnd = errors.New("The output of an ending agent could not be screened.")

// emitTaken numbers one report of a keeper. A full buffer holds it until there is space, and the
// client's reader then stands still: the keeper keeps its later reports. The mark names the
// keeper's report, whose sequence the link writes in the same write as the event.
func (r *Runner) emitTaken(l *lead, event *linkv1.Event, mark keeperTakenMark) (uint64, error) {
	ctx := r.ctx
	if mark.key != "" {
		ctx = WithKeeperTaken(r.ctx, mark.key, mark.sequence)
	}
	parked := false
	for r.ctx.Err() == nil {
		var ready <-chan struct{}
		if r.opts.SpaceAvailable != nil {
			ready = r.opts.SpaceAvailable()
		}
		number, err := r.opts.Emit(ctx, event)
		switch {
		case errors.Is(err, ErrStaleOutputScreening):
			return 0, err
		case errors.Is(err, ErrScreeningUnavailable):
			// The source of the secrets cannot be read for now. The report waits and is tried
			// again, and the agent goes on (issue 1745). The reader of the keeper stands still
			// meanwhile. Once an end of the agent was asked for, such as a stop, the report is given
			// up, so that the reader goes on to the stop's outcome and the keeper's end (finding m3
			// of the review of the client of 2026-12-02).
			r.mu.Lock()
			ending := l.endReason != 0
			r.mu.Unlock()
			if ending {
				return 0, errUnscreenedAtEnd
			}
			timer := time.NewTimer(outputInterval)
			select {
			case <-timer.C:
			case <-ready:
			case <-r.ctx.Done():
			}
			timer.Stop()
			continue
		case err != nil:
			return 0, errRunnerReport
		case number != 0:
			return number, nil
		case ready == nil:
			return 0, errRunnerReport
		}
		if !parked {
			parked = true
			if err := r.checkpoint(r.ctx, "output-backpressured", l, 0); err != nil {
				return 0, err
			}
		}
		select {
		case <-ready:
		case <-r.ctx.Done():
		}
	}
	return 0, r.ctx.Err()
}

// takeStarted numbers the AgentStarted of a start, which ends the start's command.
func (r *Runner) takeStarted(l *lead, event *linkv1.Event, mark keeperTakenMark) error {
	r.mu.Lock()
	preparing := l.preparing
	r.mu.Unlock()
	if !preparing {
		// A start that this process attached in its recovery before its AgentStarted was numbered
		// answers the earlier process's StartAgent now (keptStartAction).
		number, err := r.emitTaken(l, event, mark)
		r.mu.Lock()
		if number > 0 {
			closeOnce(l.startNumber)
		} else if r.ctx.Err() == nil {
			l.loseStartLocked()
		}
		r.mu.Unlock()
		return err
	}
	err := r.checkpoint(r.ctx, "before-agent-started-buffered", l, 0)
	var number uint64
	if err == nil {
		number, err = r.emitTaken(l, event, mark)
	}
	if number > 0 {
		close(l.startNumber)
		_ = r.checkpoint(r.ctx, "after-agent-started-buffered", l, number)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if number == 0 && r.ctx.Err() != nil {
		// The client stops before it numbered the start. The keeper keeps the agent, and the next
		// client takes the AgentStarted from it (issue 1871).
		return err
	}
	l.preparing = false
	if number == 0 {
		l.loseStartLocked()
		close(l.startAbort)
		r.signalEndLocked(l, reasonOther, true)
		l.beforeStart = true
	}
	return err
}

// keeperGone starts the release of a start whose keeper proved its group gone.
func (r *Runner) keeperGone(l *lead, link *keeperLink, gone *keeperv1.GroupGone) {
	r.mu.Lock()
	if link.resuming {
		// The keeper of the current build could not resume the session of a handover. The start
		// had started, so the agent ends.
		gone = &keeperv1.GroupGone{Reason: reasonRunnerUpdated}
	}
	link.resuming = false
	link.endHandover()
	link.end = gone
	select {
	case <-link.gone:
	default:
		close(link.gone)
	}
	if l.endReason == 0 {
		l.endReason = gone.GetReason()
		if l.endReason == 0 {
			l.endReason = reasonOther
		}
		l.beforeStart = gone.GetBeforeStarted()
	}
	if l.preparing && !l.beforeStart {
		l.beforeStart = gone.GetBeforeStarted()
	}
	l.preparing = false
	var message string
	if l.beforeStart && gone.GetBeforeStarted() && l.endReason == gone.GetReason() {
		message = r.opts.Filter.diagnostic(gone.GetErrorMessage())
	}
	r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason, BeforeStart: l.beforeStart, ErrorMessage: message})
	r.mu.Unlock()
}

// keeperLost starts the release of a start whose keeper connection closed without an end. The client
// that stops leaves its keepers alone.
func (r *Runner) keeperLost(l *lead, link *keeperLink) {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-link.gone:
		return
	default:
	}
	if r.closing || l.keeper != link {
		return
	}
	l.loseStartLocked()
	if l.endReason == 0 {
		l.endReason = reasonExited
		l.beforeStart = l.preparing
		// A keeper that held its end when the client attached it was not handing over: its channel
		// only holds commands until the end is read. Its loss ends the start as exited, and the
		// server does not resume the agent (finding m1 of the review of the client of 2026-12-02).
		// A handover that such a keeper began reaches handedOver, and the reader then resumes it.
		if link.resuming || link.handover != nil && !link.heldEnd {
			l.endReason, l.beforeStart = reasonRunnerUpdated, false
		}
	}
	link.resuming = false
	link.endHandover()
	l.preparing = false
	close(link.gone)
	r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason, BeforeStart: l.beforeStart})
}

// answerKeeperTool relays one tool call of a keeper to the server, with the client's run.
//
// The call ends when the keeper stops waiting for it: toolsRelayBudget after the call began, which
// its identifier records. A client that took the call late, after a restart, therefore never runs
// it after the agent read that it did not run. A final refusal of the link reaches the agent as a
// refusal with its sentence, as on the path without a keeper; only a server that stayed away is
// answered as unavailable. A client that stops answers nothing, and the keeper keeps the call for
// the next client.
func (r *Runner) answerKeeperTool(l *lead, link *keeperLink, call *keeperv1.ToolCall) {
	defer func() {
		link.mu.Lock()
		link.tools--
		link.mu.Unlock()
		r.mu.Lock()
		r.handOverLocked(l, link)
		r.mu.Unlock()
	}()
	answer := &keeperv1.ToolAnswer{CallId: call.GetCallId()}
	request := proto.Clone(call.GetRequest()).(*linkv1.CallToolRequest)
	r.mu.Lock()
	request.AgentId, request.StartId, request.RunId, request.CallId = l.agent, l.id, l.run, call.GetCallId()
	r.mu.Unlock()
	now := time.Now()
	deadline := now.Add(toolsRelayBudget)
	if began, ok := toolCallBegan(call.GetCallId()); ok && began.Before(now) {
		budget := toolsRelayBudget - keeperToolMargin
		if request.GetBrowserTab() != nil {
			budget = browserBudget(request)
		}
		if end := began.Add(budget); end.Before(deadline) {
			deadline = end
		}
	}
	var response *linkv1.CallToolResponse
	var err error
	switch {
	case r.opts.Tools == nil:
		err = errToolsNoLink
	case !now.Before(deadline):
		err = context.DeadlineExceeded
	default:
		ctx, cancel := context.WithDeadline(r.ctx, deadline)
		// A keeper sends run_tests without a source, because only the client holds the link that
		// stores one (rules 15 to 19 of the testing client).
		if tests := request.GetRunTests(); tests != nil && tests.GetSource() == nil {
			r.mu.Lock()
			folder := ""
			if l.checkout != nil {
				folder = l.checkout.Path
			}
			r.mu.Unlock()
			// The parent may have reattached after restarting. The saved start
			// still identifies the tool scope granted to the keeper.
			start, _ := r.readStartRequest(request.GetStartId())
			scope := startToolScope(start)
			if err = r.prepareTestSource(ctx, folder, request.GetAgentId(), request.GetStartId(), scope, tests); err != nil {
				response, err = toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, err), nil
			}
		}
		// A keeper runs with the agent's environment only, which names no Git, so the client adds
		// the tree of a finish's commit that the keeper could not name (rule 57 of the testing client).
		if finish := request.GetFinishTask(); finish != nil {
			r.mu.Lock()
			folder := ""
			if l.checkout != nil {
				folder = l.checkout.Path
			}
			r.mu.Unlock()
			start, _ := r.readStartRequest(request.GetStartId())
			if err = observeFinish(ctx, folder, startToolScope(start), finish); err != nil {
				response, err = toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, err), nil
			}
		}
		// The head of a lead's question for a reviewer comes from the client for the same reason.
		if ask := request.GetAskOwner(); ask != nil && ask.HeadCommit == nil {
			r.mu.Lock()
			folder := ""
			if l.checkout != nil {
				folder = l.checkout.Path
			}
			r.mu.Unlock()
			observeReviewAsk(ctx, folder, ask)
		}
		if response == nil && err == nil {
			response, err = r.opts.Tools.CallTool(ctx, request)
			if err == nil && response.GetRepairCheckout().GetAssignment() != nil {
				response = r.repairToolResult(ctx, request, response)
			}
			// A keeper holds no checkout and no Git, so the client reads the source lines that the
			// server granted the dedicated Architecture agent, before the answer reaches the keeper.
			if err == nil && response.GetArchitecture().GetSource() != nil {
				r.mu.Lock()
				architecture := l.record.ArchitectureTools
				r.mu.Unlock()
				if !architecture {
					// A record that was rebuilt may lack the mark. The saved start decides then.
					started, startErr := r.readStartRequest(request.GetStartId())
					architecture = startErr == nil && architectureStart(started)
				}
				response = r.architectureSourceResult(ctx, architecture, request, response)
			}
		}
		cancel()
	}
	switch {
	case err == nil:
		answer.Answer = &keeperv1.ToolAnswer_Response{Response: response}
	case r.ctx.Err() != nil:
		return
	case errors.Is(err, errToolsNoLink):
		answer.Answer = &keeperv1.ToolAnswer_Response{Response: toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, errToolsNoLink)}
	case toolRelayError(err) == errToolsNoAnswer:
		answer.Answer = &keeperv1.ToolAnswer_Unavailable{Unavailable: &keeperv1.ToolUnavailable{}}
	default:
		answer.Answer = &keeperv1.ToolAnswer_Response{Response: toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, toolRelayError(err))}
	}
	frame := &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_ToolAnswer{ToolAnswer: answer}}
	if proto.Size(frame) > keeperFrameLimit {
		// A reply of the link's full size does not fit with the frame around it. The keeper would
		// never receive it, so the agent reads that the call ran.
		answer.Answer = &keeperv1.ToolAnswer_Response{Response: toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, errToolsReplyLarge)}
	}
	link.conn.push(frame)
}

// answerKeeperInstructions fetches the start's instructions once for its keeper.
func (r *Runner) answerKeeperInstructions(l *lead, link *keeperLink) {
	answer := &keeperv1.Instructions{}
	var response *linkv1.GetStartInstructionsResponse
	var err error
	if r.opts.Instructions != nil {
		ctx, cancel := context.WithTimeout(r.ctx, instructionsLastGap+keeperDialLimit)
		response, err = r.opts.Instructions.GetStartInstructions(ctx, &linkv1.GetStartInstructionsRequest{
			AgentId: l.agent, StartId: l.id,
		})
		cancel()
	}
	if r.opts.Instructions == nil || err != nil {
		answer.Answer = &keeperv1.Instructions_Unavailable{Unavailable: &keeperv1.InstructionsUnavailable{}}
	} else {
		answer.Answer = &keeperv1.Instructions_Response{Response: response}
	}
	link.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Instructions_{Instructions_: answer}})
}

// admitKept hands a command of an agent to its keeper. It reports false when the start has no
// keeper, and the command then takes the path of a start without one.
func (r *Runner) admitKept(cmd *linkv1.Command, canStart func() bool) (action, bool) {
	command := &keeperv1.AgentCommand{CommandId: cmd.GetId()}
	var start string
	// A stop that the keeper may refuse ends nothing before the keeper took it. Its supervisor then saves the
	// decision to keep the checkout, as it does for CloseWhenIdle.
	stop, sure := false, !cmd.GetStopAgent().GetMayRefuse()
	switch action := cmd.GetAction().(type) {
	case *linkv1.Command_Prompt:
		start, command.Command = action.Prompt.GetStartId(), &keeperv1.AgentCommand_Prompt{Prompt: action.Prompt}
	case *linkv1.Command_Steer:
		start, command.Command = action.Steer.GetStartId(), &keeperv1.AgentCommand_Steer{Steer: action.Steer}
	case *linkv1.Command_CancelTurn:
		start, command.Command = action.CancelTurn.GetStartId(), &keeperv1.AgentCommand_CancelTurn{CancelTurn: action.CancelTurn}
	case *linkv1.Command_StopAgent:
		start, command.Command = action.StopAgent.GetStartId(), &keeperv1.AgentCommand_StopAgent{StopAgent: action.StopAgent}
		stop = true
	case *linkv1.Command_CloseWhenIdle:
		start, command.Command = action.CloseWhenIdle.GetStartId(), &keeperv1.AgentCommand_CloseWhenIdle{CloseWhenIdle: action.CloseWhenIdle}
	case *linkv1.Command_AnswerRequest:
		start, command.Command = action.AnswerRequest.GetStartId(), &keeperv1.AgentCommand_AnswerRequest{AnswerRequest: action.AnswerRequest}
	case *linkv1.Command_SetLevel:
		start, command.Command = action.SetLevel.GetStartId(), &keeperv1.AgentCommand_SetLevel{SetLevel: action.SetLevel}
	case *linkv1.Command_SetChoices:
		start, command.Command = action.SetChoices.GetStartId(), &keeperv1.AgentCommand_SetChoices{SetChoices: action.SetChoices}
	case *linkv1.Command_Compact:
		start, command.Command = action.Compact.GetStartId(), &keeperv1.AgentCommand_Compact{Compact: action.Compact}
	default:
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.leads[start]
	if l == nil || l.keeper == nil || r.closing || l.agent != agentOf(cmd) {
		return nil, false
	}
	if cmd.GetStopAgent().GetKeepCheckout() && sure {
		// The client releases a kept start, so it keeps the checkout itself (native_close.go).
		if err := r.saveKeepCheckout(l.id); err != nil {
			return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionFailed, err }), true
		}
		l.keepCheckout = true
	}
	link := l.keeper
	if wait := link.waitHandover(); wait != nil {
		if stop && sure {
			return r.stopDuringHandoverLocked(l, link, command, canStart), true
		}
		if stop && link.handed == nil && !link.resuming && !link.heldEnd {
			// The older keeper still runs the agent, and an unsent draft can hold the handover without
			// an end. The keeper does not know that it may refuse, so the server asks again.
			return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionFailed, nil }), true
		}
		// The command waits until a keeper of the current build holds the session, and then takes
		// the path of any command.
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			select {
			case <-wait:
			case <-ctx.Done():
				return actionFailed, ctx.Err()
			}
			run, err := r.Admit(cmd, canStart)
			if err != nil {
				return actionFailed, err
			}
			return run(ctx)
		}), true
	}
	if !link.alive() {
		if !stop {
			return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
				return refusedAction(ctx, canStart)
			}), true
		}
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			// The connection can close before its reader took the last reports and began the release.
			select {
			case <-link.gone:
			case <-ctx.Done():
				return actionFailed, ctx.Err()
			}
			return actionDone, r.waitLeadRelease(ctx, l)
		}), true
	}
	// A command that the keeper took is answered with the keeper's outcome, even past its expiry:
	// a recorded result comes before every rule of expiry.
	if !link.took(cmd.GetId()) && !allowed(canStart) {
		if answer := cmd.GetAnswerRequest(); answer != nil {
			// The server closes the request as not delivered and refuses every later answer. The
			// keeper denies it, so that the adapter does not wait for ever. The denial has a command
			// identifier of its own, so the expired command is never answered with its outcome.
			link.send(&keeperv1.AgentCommand{CommandId: cmd.GetId() + "/expired", Command: &keeperv1.AgentCommand_AnswerRequest{
				AnswerRequest: deniedAnswer(answer),
			}})
		}
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionExpired, nil }), true
	}
	if !sure && link.older && !link.took(cmd.GetId()) {
		// A keeper of an earlier build does not know that it may refuse. The server asks again, and by then
		// this keeper handed its session over.
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionFailed, nil }), true
	}
	if stop && sure && l.endReason == 0 {
		l.endReason = reasonStopped
		l.beforeStart = l.preparing
	}
	switch command.GetCommand().(type) {
	case *keeperv1.AgentCommand_Prompt, *keeperv1.AgentCommand_Steer, *keeperv1.AgentCommand_Compact:
		link.turnOpen = true
	}
	answer := link.send(command)
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		var outcome linkv1.CommandOutcome
		select {
		case outcome = <-answer:
		case <-link.gone:
			if !stop {
				return actionFailed, nil
			}
			outcome = actionDone
		case <-ctx.Done():
			return actionFailed, ctx.Err()
		}
		if stop && outcome == actionDone {
			return actionDone, r.waitLeadRelease(ctx, l)
		}
		// A keeper that resumes the session after a handover applies the level of the saved request.
		if level := cmd.GetSetLevel(); level != nil && outcome == actionDone && r.keepStartLevel(start, level.GetLevel()) != nil {
			return actionFailed, nil
		}
		// It applies the model and the effort of the saved request as well (choices.go).
		if choices := cmd.GetSetChoices(); choices != nil && outcome == actionDone && r.keepStartChoices(start, choices) != nil {
			return actionFailed, nil
		}
		return outcome, nil
	}), true
}

// stopDuringHandoverLocked ends an agent whose handover runs. It never waits for the handover, whose
// idle moment may never come while the terminal holds an unsent draft (issue 2533). A keeper that
// runs the agent gets the stop at once. Between two keepers, the preparation of the next one ends, and
// with it the installation of a development tool. The command is answered after the release that the
// stop caused. Runner.mu is held.
func (r *Runner) stopDuringHandoverLocked(l *lead, link *keeperLink, command *keeperv1.AgentCommand, canStart func() bool) action {
	if !link.took(command.GetCommandId()) && !allowed(canStart) {
		return r.action(func(context.Context) (linkv1.CommandOutcome, error) { return actionExpired, nil })
	}
	var answer <-chan linkv1.CommandOutcome
	switch {
	case link.handed == nil && link.heldEnd:
		// The agent's group is gone, and the keeper's next frame is its end or its session. An end
		// keeps its own reason, and handedOver ends the agent instead of resuming the session.
		link.stopHanded = true
	case link.handed == nil && link.alive():
		l.stopHandover(reasonStopped)
		answer = link.send(command)
	default:
		// The old keeper is gone and no new one started. The agent ends here, so that it never
		// launches again, for example with a sign-in that the owner just removed.
		l.stopHandover(reasonStopped)
	}
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		for {
			r.mu.Lock()
			released, current := l.release != nil, l.keeper
			wait := current.waitHandover()
			r.mu.Unlock()
			if released {
				return actionDone, r.waitLeadRelease(ctx, l)
			}
			if wait == nil {
				// A keeper of the current build took over before the stop reached it. It got EndNow.
				wait = current.gone
			}
			select {
			case outcome := <-answer:
				answer = nil
				if outcome != actionDone && link.alive() {
					return outcome, nil
				}
			case <-wait:
			case <-ctx.Done():
				return actionFailed, ctx.Err()
			}
		}
	})
}

// agentOf returns the agent that a command of an agent names.
func agentOf(cmd *linkv1.Command) string {
	switch action := cmd.GetAction().(type) {
	case *linkv1.Command_Prompt:
		return action.Prompt.GetAgentId()
	case *linkv1.Command_Steer:
		return action.Steer.GetAgentId()
	case *linkv1.Command_CancelTurn:
		return action.CancelTurn.GetAgentId()
	case *linkv1.Command_StopAgent:
		return action.StopAgent.GetAgentId()
	case *linkv1.Command_CloseWhenIdle:
		return action.CloseWhenIdle.GetAgentId()
	case *linkv1.Command_AnswerRequest:
		return action.AnswerRequest.GetAgentId()
	case *linkv1.Command_SetLevel:
		return action.SetLevel.GetAgentId()
	case *linkv1.Command_SetChoices:
		return action.SetChoices.GetAgentId()
	case *linkv1.Command_Compact:
		return action.Compact.GetAgentId()
	}
	return ""
}

// keeperRecovery attaches to the keeper of a record that a keeper wrote. A keeper that cannot be
// attached is ended through its process, and the record then takes the path of an ended start. A
// keeper of another protocol version was sent EndNow, and its start ends with "client updated",
// which the second result names.
//
// A keeper whose agent ended while no client was attached has let go of the lease, but it lives on
// and holds the agent's reports and its end, with the reason, or the session of a handover. The
// client attaches it as well, so those arrive once and the start ends with its real reason.
func (r *Runner) keeperRecovery(ctx context.Context, record guardJournal) (*lead, linkv1.AgentReportReason) {
	if !nativeAgentExecution || !record.kept() || record.Phase != guardKept || record.GroupGone || len(record.ReleaseReason) != 0 {
		return nil, 0
	}
	held, err := keeperLeaseHeld(r.journalPath(record.StartID))
	if err != nil || !held && (bootChanged(record) || keeperProcessGone(record)) {
		return nil, 0
	}
	link, err := r.attachKeeper(ctx, record)
	if errors.Is(err, errKeeperVersion) {
		return nil, reasonRunnerUpdated
	}
	if err != nil {
		endKeeperProcess(record)
		return nil, 0
	}
	link.older, link.heldEnd = r.olderKeeper(link.attached), !held
	if !held {
		// The keeper's agent is gone, and the keeper holds its end or a handover behind the reports
		// that it held. Commands wait until that frame is read: keeperGone and the resumed keeper
		// close the channel (finding m1 of the second review of the keeper).
		link.handover = make(chan struct{})
	}
	l := newLead(record.AgentID, record.StartID, r.opts.RunID)
	l.record, l.held, l.keeper, l.kept, l.worktree = record, true, link, true, record.Worktree
	l.startNumber = make(chan struct{})
	if link.taken > 0 {
		// The keeper's first report is its AgentStarted, so a keeper with a numbered report has
		// started. A keeper without one is still in its setup, or holds its AgentStarted for this
		// process, and takeStarted closes the channel once it is numbered.
		close(l.startNumber)
	}
	if checkout := reopenCheckout(record); checkout != nil {
		if r.claims.claimFor(l.id, l.agent, record.SharedClaimAgent, checkout.Path, checkout.Dir) == 0 {
			l.checkout = checkout
		} else {
			_ = checkout.Dir.Close()
		}
	}
	// The original start bound this thread before the client restarted.
	if request, err := r.readStartRequest(l.id); err == nil && request.AgentId == l.agent && record.matchesChatScope(request) {
		r.usage.bindSignIn(l.id, request.GetHarness(), request.GetAccountId(), request.GetSignInId())
	}
	return l, 0
}

// reopenCheckout opens the folder of a record again, when it is still the recorded folder. Its
// release requires the Git identity that the start saw (issue 1783).
func reopenCheckout(record guardJournal) *folders.Reserved {
	dir, err := openRunnerCheckout(record.CheckoutPath)
	if err != nil {
		return nil
	}
	if !record.matchesCheckout(dir) {
		_ = dir.Close()
		return nil
	}
	return folders.ReopenReserved(dir, record.CheckoutPath, nil, record.Unborn, record.GitIdentity, record.devicesKept())
}

// keeperLeaseHeld reports whether a process holds the lease of a journal, which a living keeper
// does.
func keeperLeaseHeld(path string) (bool, error) {
	lease, err := openGuardLease(path, false)
	if err != nil {
		return false, err
	}
	defer lease.Close()
	err = platform.Lock(lease)
	switch {
	case err == nil:
		_ = platform.Unlock(lease)
		return false, nil
	case errors.Is(err, platform.ErrLocked):
		return true, nil
	default:
		return false, errGuardJournal
	}
}

// keeperProcessGone reports whether the keeper of a record has exited.
func keeperProcessGone(record guardJournal) bool {
	process, err := nativeGuardProcess(record.KeeperPID)
	return err != nil || process.start != record.KeeperStartTime || process.exited
}

// removeLeadKeeperFiles removes the files of the lead's keeper, or of the keeper that handed over
// when the handover failed before a keeper of the current build wrote its record.
func (r *Runner) removeLeadKeeperFiles(l *lead) {
	if l.record.kept() {
		r.removeKeeperFiles(l.record)
	} else if l.replacedKeeper.kept() {
		r.removeKeeperFiles(l.replacedKeeper)
	} else if l.record.Handover {
		// A client that restarted knows the old keeper only by the start, which names its files.
		r.removeKeeperFiles(guardJournal{StartID: l.id, KeeperDir: r.keeperDir(l.id)})
	}
}

// removeKeeperFiles removes the keeper's folder and the client's record of the reports it took,
// after the start's release is numbered.
func (r *Runner) removeKeeperFiles(record guardJournal) {
	if record.KeeperDir != "" && filepath.Dir(record.KeeperDir) == r.dir && filepath.Base(record.KeeperDir) == filepath.Base(r.keeperDir(record.StartID)) {
		_ = os.RemoveAll(record.KeeperDir)
	}
	if socketDir := filepath.Dir(record.KeeperSocket); filepath.Base(record.KeeperSocket) == keeperSocketName &&
		validKeeperSocketDir(socketDir) {
		removeKeeperSockets(socketDir)
	}
	_ = os.Remove(r.takenPath(record.StartID))
	_ = os.Remove(r.startPath(record.StartID))
	// A start that ended while no client watched leaves its sandbox's temporary folder, which goes
	// with the release as after the guard's proof (stage 2, part 12, rule 23).
	if record.StartID != "" {
		_ = sandbox.RemoveTempFolder(r.opts.StateDir, record.StartID)
	}
	if r.opts.KeeperTaken != nil && record.KeeperSecret != "" {
		_ = r.opts.KeeperTaken.ForgetKeeperTaken(keeperTakenKey(record))
	}
}

// keeperSocketBase chooses a parent for a private keeper socket folder. MkdirTemp
// creates the folder for this user with mode 0700. Its random suffix is at most ten bytes.
func keeperSocketBase() string {
	if base := filepath.Clean(os.Getenv("XDG_RUNTIME_DIR")); privateKeeperFolder(base) &&
		validKeeperSocketDir(filepath.Join(base, keeperSocketPrefix+"0123456789")) {
		return base
	}
	return "/tmp"
}

// removeKeeperSockets removes the two sockets that a keeper may leave and then its socket folder,
// which is removed only when it is empty.
func removeKeeperSockets(dir string) {
	_ = os.Remove(filepath.Join(dir, keeperSocketName))
	_ = os.Remove(filepath.Join(dir, keeperToolsSocketName))
	_ = os.Remove(dir)
}

// EndAgentsMain ends every agent of the client's state folder through its keeper, and every keeper
// of the folder that still runs, for the removal of the client. It needs no lock of the state
// folder, so a running client may still hold it. It returns 0 when every keeper ended.
func EndAgentsMain(stateDir string) int {
	dir := filepath.Join(stateDir, "runner")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		return 1
	}
	status := 0
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		record, err := readGuardJournal(path)
		if err != nil || !record.kept() || record.Phase != guardKept || record.GroupGone {
			continue
		}
		if !nativeAgentExecution {
			// The Windows client cannot stop or certify a Unix keeper.
			status = 1
			continue
		}
		// A keeper that let go of the lease proved its agent's group gone, and it holds the end for
		// the next client. A removal starts no next client, so that keeper ends as well.
		if held, err := keeperLeaseHeld(path); err != nil || !held && keeperProcessGone(record) {
			continue
		}
		if !endKeeperByFrame(dir, record) && !endKeeperProcess(record) {
			status = 1
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), keeperEndLimit)
		for ctx.Err() == nil {
			if held, err := keeperLeaseHeld(path); err == nil && !held && keeperProcessGone(record) {
				break
			}
			time.Sleep(guardPollInterval)
		}
		if ctx.Err() != nil {
			status = 1
		}
		cancel()
	}
	return status
}

// endKeeperByFrame attaches to a keeper and sends EndNow.
func endKeeperByFrame(dir string, record guardJournal) bool {
	r := &Runner{dir: dir, opts: Options{RunID: "end-agents"}}
	link, err := r.attachKeeper(context.Background(), record)
	if errors.Is(err, errKeeperVersion) {
		// The attach sent EndNow already.
		return true
	}
	if err != nil {
		return false
	}
	link.endNow()
	// The writer sends the frame; the keeper's end closes the connection, which the reader sees.
	// The keeper relays the checkpoints of its runner to the attached client when the client runs
	// with checkpoints, which only tests do, and its stop of a start that never spawned waits for
	// stop-latched. This client passes each one, as a client without a checkpoint of its own does,
	// so that the stop goes on (issue 1888).
	go func() {
		for {
			frame, err := readKeeperFrame(link.conn.raw)
			if err != nil {
				link.conn.close()
				return
			}
			if checkpoint := frame.GetCheckpoint(); checkpoint != nil {
				link.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_CheckpointPassed{
					CheckpointPassed: &keeperv1.CheckpointPassed{Id: checkpoint.GetId()},
				}})
			}
		}
	}()
	select {
	case <-link.conn.closed:
	case <-time.After(keeperEndLimit):
	}
	link.conn.close()
	return true
}

// handOverLocked asks a keeper of another build to hand its agent over, at a moment when the
// client sees no turn, command or tool call of it open. The keeper waits for its own idle moment
// as well. From here, the commands of the agent wait in the client. Runner.mu is held.
func (r *Runner) handOverLocked(l *lead, link *keeperLink) {
	if !r.inventoried || !link.older || link.handover != nil || link.turnOpen || r.closing || l.keeper != link ||
		l.endReason != 0 || l.release != nil || !link.alive() || !link.quiet() {
		return
	}
	link.handover = make(chan struct{})
	link.conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_HandOver{HandOver: &keeperv1.HandOver{}}})
}

// handedOver takes the session that a keeper handed over after the proof that its group is gone.
// EndNow tells the keeper that the client took it, and the keeper then ends. A keeper that names
// no session failed the handover.
func (r *Runner) handedOver(l *lead, link *keeperLink, handed *keeperv1.HandedOver) {
	session := handed.GetSessionId()
	if !acpIdentifier(session, acpResumedSessionLimit) {
		r.keeperGone(l, link, &keeperv1.GroupGone{Reason: reasonRunnerUpdated})
		return
	}
	r.mu.Lock()
	link.handed = &session
	if link.stopHanded {
		l.stopHandover(reasonStopped)
	}
	if link.handover == nil {
		// A keeper that an earlier client asked hands over to this one.
		link.handover = make(chan struct{})
	}
	select {
	case <-link.gone:
	default:
		close(link.gone)
	}
	r.mu.Unlock()
	link.endNow()
}

// resumeHandover starts a keeper of the client's current build for a start whose keeper handed its
// agent over. The new keeper resumes the same session without a turn, in the same folder, with the
// start's mode, model, effort, instructions and tools. The start stays the same, so the client
// reports nothing. A handover that fails ends the agent with "client updated", and the server
// resumes it by itself.
func (r *Runner) resumeHandover(l *lead, old *keeperLink) {
	r.mu.Lock()
	ending := l.endReason != 0
	r.mu.Unlock()
	link, err := (*keeperLink)(nil), errRunnerStopping
	if !ending {
		// An agent that was stopped during its handover, for example by the removal of the
		// machine, is not resumed.
		link, err = r.respawnKeeper(l, old)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		link.handover, link.resuming = old.handover, true
		l.keeper = link
		if r.closing {
			if l.endReason != 0 {
				// The agent was stopped while its new keeper started, and the client ends now. SIGTERM
				// ends the agent as a stop does, so no keeper keeps it.
				endKeeperProcess(l.record)
			}
			// The client ends. The new keeper keeps the agent for the next client.
			link.conn.close()
			return
		}
		if l.endReason != 0 {
			link.endNow()
		}
		r.workers.Go(func() { r.readKeeper(l, link) })
		return
	}
	if l.endReason == 0 {
		l.endReason = reasonRunnerUpdated
	}
	l.beforeStart = false
	old.endHandover()
	r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
}

// stopHandover ends the agent whose handover runs, and its preparation with it. Runner.mu is held.
func (l *lead) stopHandover(reason linkv1.AgentReportReason) {
	if l.endReason == 0 {
		l.endReason = reason
	}
	if l.abortHandover != nil {
		l.abortHandover()
	}
}

// handoverStopped reports whether the agent was stopped while its handover ran.
func (r *Runner) handoverStopped(l *lead) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return l.endReason != 0
}

// respawnKeeper waits until the keeper that handed over has ended, makes the start's record ready
// for a new keeper, and starts one of the client's current build that resumes the handed session.
func (r *Runner) respawnKeeper(l *lead, old *keeperLink) (*keeperLink, error) {
	// A stop ends the whole preparation, from the wait for the older keeper to the launch.
	whole, abort := context.WithCancel(r.ctx)
	defer abort()
	ctx, cancel := context.WithTimeout(whole, cmp.Or(r.opts.GuardStartupLimit, guardStartupLimit))
	defer func() { cancel() }()
	r.mu.Lock()
	l.abortHandover = abort
	record, session, checkout := l.record, *old.handed, l.checkout
	r.mu.Unlock()
	if r.handoverStopped(l) {
		return nil, errRunnerStopping
	}
	path := r.journalPath(l.id)
	for {
		held, err := keeperLeaseHeld(path)
		if err != nil {
			return nil, err
		}
		if !held && keeperProcessGone(record) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(guardPollInterval):
		}
	}
	request, err := r.readStartRequest(l.id)
	if err != nil || checkout == nil || !record.matchesChatScope(request) {
		return nil, errGuardJournal
	}
	request.ResumeSessionId, request.Goal, request.OpeningTurn = &session, "", 0
	// The session that the older keeper left is newer than the backup that the start restored.
	request.RestoreSessionBackup = false
	// The keeper that handed over wrote the start's highest request number into the journal.
	written, err := readGuardJournal(path)
	if err != nil || written.StartID != record.StartID {
		return nil, errGuardJournal
	}
	pending := guardJournal{
		AgentID: record.AgentID, StartID: record.StartID, RunID: l.run, Phase: guardPendingLaunch,
		CheckoutPath: record.CheckoutPath, Device: record.Device, Inode: record.Inode, Unborn: record.Unborn,
		GlobalChatID: record.GlobalChatID, ArchitectureTools: record.ArchitectureTools, StarterTools: record.StarterTools,
		GitIdentity: record.GitIdentity, CheckoutBoot: record.CheckoutBoot,
		FirstCommit: record.FirstCommit, Worktree: record.Worktree, SharedClaimAgent: record.SharedClaimAgent,
		Requests: written.Requests, Handover: true,
	}
	// A restart of the machine before the new keeper writes its record is proved by the boot.
	pending.PendingBoot, _ = nativeGuardBoot()
	r.mu.Lock()
	err = r.saveJournal(pending)
	if err == nil {
		l.record, l.replacedKeeper = pending, record
	}
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// The new keeper numbers its reports from one, under a key of its own.
	if err := r.writeTaken(l.id, 0); err != nil {
		return nil, err
	}
	if r.opts.KeeperTaken != nil && record.KeeperSecret != "" {
		_ = r.opts.KeeperTaken.ForgetKeeperTaken(keeperTakenKey(record))
	}
	var development devenv.Selection
	if r.opts.Isolation.needsDevelopment(request) {
		ctx, cancel, err = prepareOutsideStartupBudget(whole, ctx, cancel, func(ctx context.Context) error {
			development, err = r.prepareStartDevelopment(ctx, l)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	// A client that restarted holds neither the sign-in nor the agent files of the start, and the
	// launch is refused without the receipt of the files.
	ctx = awaitAdoption(ctx)
	if r.handoverStopped(l) {
		return nil, errRunnerStopping
	}
	if reason := r.prepareSignIn(ctx, l, request); reason != startPrepared {
		return nil, acpStartError(reason)
	}
	launch, err := r.resolveLaunch(ctx, l, request, development)
	if err != nil {
		return nil, err
	}
	if r.handoverStopped(l) {
		return nil, errRunnerStopping
	}
	return r.spawnKeeper(ctx, l, request, launch)
}
