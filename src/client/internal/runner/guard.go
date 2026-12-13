package runner

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
)

type guardSpec struct {
	Helper       string
	Launch       adapterLaunch
	Directory    *os.File
	Env          []string
	JournalPath  string
	StartupLimit time.Duration
	// Terminal is the pseudo-terminal of a sign-in program (signin_terminal.go). The program uses it
	// as its standard input, output and error, and Input and Output stay nil. The caller keeps it.
	Terminal *os.File
	// CommandFileLimit caps each file written by a one-shot command and records its exit result.
	CommandFileLimit uint64
}

type guardProcess struct {
	Input  io.WriteCloser
	Output io.ReadCloser
	// skippedReadOnlyFolders comes from the leader's mount plan before the adapter starts.
	skippedReadOnlyFolders []string

	control          *os.File
	done             chan struct{}
	result           error
	commandSucceeded bool // Read after GroupGone succeeds.
}

var errGuardStart = errors.New("runner: guard could not start")
var errGuardAdapter = errors.New("runner: adapter is missing or has changed")
var errGuardAdapterWritable = fmt.Errorf("%w: an adapter file is group-writable or world-writable", errGuardAdapter)
var errGuardAdapterLaunch = fmt.Errorf("%w: the launch or its environment is invalid", errGuardAdapter)
var errGuardAdapterVerify = fmt.Errorf("%w: the guard could not verify or execute the adapter", errGuardAdapter)

// guardAdapterRefusal returns the guard's fixed display text without any local error details.
func guardAdapterRefusal(err error) string {
	switch {
	case errors.Is(err, errGuardAdapterWritable):
		return "An adapter file is group-writable or world-writable."
	case errors.Is(err, errGuardAdapterLaunch):
		return "The adapter launch or its environment is invalid."
	case errors.Is(err, errGuardAdapterVerify):
		return "The guard could not verify or execute the adapter."
	default:
		return ""
	}
}

const (
	guardPrepared        = 'p'
	guardAllowSpawn      = 'g'
	guardStarted         = 's'
	guardAdapterFailed   = 'f'
	guardAdapterExited   = 'e'
	guardAdapterWritable = 'w'
	// This exit code reports command failure after the guard has proved the group is gone.
	guardCommandFailedExit = 2

	guardStartupLimit = 120 * time.Second
	guardTermGrace    = 250 * time.Millisecond
	guardKillLimit    = 5 * time.Second
	// The handoff can carry environment values that expand when encoded. It travels by pipe.
	guardHandoffLimit = keeperHandoffLimit

	// guardCleanupLimit is the supervisor's one budget from the end of the
	// session to the proof that the group is gone.
	guardCleanupLimit = guardTermGrace + guardKillLimit
	// guardProofReserve is the time left after that budget, within the
	// client's wait, to write and sync the proof and to exit.
	guardProofReserve = 2 * time.Second
)

// The client waits acpCleanupLimit for the proof. This constant does not
// compile when the supervisor's budget and its reserve no longer fit inside.
const _ = uint64(acpCleanupLimit - guardCleanupLimit - guardProofReserve)

func startGuard(ctx context.Context, spec guardSpec) (*guardProcess, error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(spec.StartupLimit, guardStartupLimit))
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	helper := spec.Helper
	if helper == "" {
		var err error
		helper, err = os.Executable()
		if err != nil {
			return nil, fmt.Errorf("%w: find the client executable: %v", errGuardStart, err)
		}
	}
	if !filepath.IsAbs(helper) {
		return nil, fmt.Errorf("%w: the helper path must be absolute", errGuardStart)
	}
	env, ok := guardEnvironment(spec.Env, spec.Launch)
	if !ok || !validGuardLaunch(spec.Launch) || !hasManagedCodexHome(spec.Launch) {
		return nil, errGuardAdapterLaunch
	}
	lease, err := openGuardLease(spec.JournalPath, true)
	if err != nil {
		return nil, fmt.Errorf("%w: open the guard lease: %v", errGuardJournal, err)
	}
	defer lease.Close()
	// A startup that runs out of time keeps the time-out as its error, and
	// prepares no journal after its deadline.
	if err := lockGuardLease(ctx, lease); err != nil {
		return nil, guardStartupError(ctx, fmt.Errorf("%w: lock the guard lease: %v", errGuardJournal, err))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := prepareGuardJournal(spec.JournalPath, spec.Directory); err != nil {
		return nil, err
	}

	var control, status, input, output guardPipe
	pipes := []*guardPipe{&control, &status, &input, &output}
	if spec.Terminal != nil {
		pipes = pipes[:2]
	}
	if err := openGuardPipes(pipes...); err != nil {
		return nil, fmt.Errorf("%w: open the guard pipes: %v", errGuardStart, err)
	}
	stdin, stdout := input.read, output.write
	if spec.Terminal != nil {
		stdin, stdout = spec.Terminal, spec.Terminal
	}
	started := false
	defer func() {
		closeGuardFiles(control.read, status.read, status.write, input.read, output.write)
		if !started {
			closeGuardFiles(control.write, input.write, output.read)
		}
	}()
	handoff := guardHandoff{
		ParentPID: os.Getpid(), JournalPath: spec.JournalPath, Launch: spec.Launch, Env: env,
		StartupLimit: spec.StartupLimit, Terminal: spec.Terminal != nil,
		CommandFileLimit: spec.CommandFileLimit,
	}
	cmd, err := startGuardHelper(ctx, helper, handoff, control.read, status.write, spec.Directory, lease, stdin, stdout)
	if err != nil {
		return nil, guardStartupError(ctx, err)
	}
	closeGuardFiles(lease, control.read, status.write, input.read, output.write)
	process := &guardProcess{Input: input.write, Output: output.read, control: control.write, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		commandFailed := spec.CommandFileLimit != 0 && cmd.ProcessState.ExitCode() == guardCommandFailedExit
		if err != nil && !commandFailed {
			process.result = errGuardUnproved
		} else {
			process.commandSucceeded = err == nil
		}
		close(process.done)
	}()
	cancelRead := context.AfterFunc(ctx, func() { _ = status.read.Close() })
	defer cancelRead()
	if readGuardByte(status.read) != guardPrepared || ctx.Err() != nil {
		return nil, guardStartupError(ctx, fmt.Errorf("%w: the helper exited before preparing the launch", errGuardStart))
	}
	if !writeGuardByte(control.write, guardAllowSpawn) {
		return nil, guardStartupError(ctx, fmt.Errorf("%w: the helper did not accept permission to spawn", errGuardStart))
	}
	switch readGuardByte(status.read) {
	case guardAdapterWritable:
		return nil, errGuardAdapterWritable
	case guardAdapterFailed:
		return nil, errGuardAdapterVerify
	case guardStarted:
		var skipped [2]byte
		if _, err := io.ReadFull(status.read, skipped[:]); err != nil {
			return nil, guardStartupError(ctx, fmt.Errorf("%w: read the guard's launch status: %v", errGuardStart, err))
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if box := spec.Launch.Sandbox; box != nil {
			mask := binary.LittleEndian.Uint16(skipped[:])
			for i, folder := range box.ReadOnlyFolders {
				if mask&(uint16(1)<<i) != 0 {
					process.skippedReadOnlyFolders = append(process.skippedReadOnlyFolders, folder)
				}
			}
		}
	default:
		return nil, guardStartupError(ctx, fmt.Errorf("%w: the helper exited without confirming the adapter launch", errGuardStart))
	}
	started = true
	return process, nil
}

func guardStartupError(ctx context.Context, fallback error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fallback
}

// Stop closes the only write end of the supervisor's control pipe.
func (p *guardProcess) Stop() error {
	if err := p.control.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		return errGuardUnproved
	}
	return nil
}

// GroupGone waits for the supervisor to prove exit and sync the proof.
func (p *guardProcess) GroupGone(ctx context.Context) error {
	select {
	case <-p.done:
		return p.result
	case <-ctx.Done():
		return ctx.Err()
	}
}

type guardPipe struct {
	read  *os.File
	write *os.File
}

func openGuardPipes(pipes ...*guardPipe) error {
	for _, pipe := range pipes {
		var err error
		pipe.read, pipe.write, err = os.Pipe()
		if err != nil {
			for _, pipe := range pipes {
				closeGuardFiles(pipe.read, pipe.write)
			}
			return err
		}
	}
	return nil
}

func closeGuardFiles(files ...*os.File) {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
}

type guardHandoff struct {
	Leader       bool
	ParentPID    int
	JournalPath  string
	Launch       adapterLaunch
	Env          []string
	StartupLimit time.Duration `json:",omitempty"`
	// Terminal says that standard input and output are the pseudo-terminal of a sign-in program,
	// which also takes it as its standard error.
	Terminal         bool   `json:",omitempty"`
	CommandFileLimit uint64 `json:",omitempty"`
}

func startGuardHelper(ctx context.Context, helper string, handoff guardHandoff, control, status, dir, lease, input, output *os.File) (*exec.Cmd, error) {
	data, err := json.Marshal(handoff)
	if err != nil {
		return nil, fmt.Errorf("%w: encode the guard handoff: %v", errGuardStart, err)
	}
	if len(data) > guardHandoffLimit {
		return nil, fmt.Errorf("%w: the handoff exceeds the size limit", errGuardStart)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("%w: open the guard handoff pipe: %v", errGuardStart, err)
	}
	defer closeGuardFiles(reader, writer)
	stopWrite := context.AfterFunc(ctx, func() { closeGuardFiles(writer) })
	defer stopWrite()
	cmd := exec.Command(helper, "agent-guard")
	cmd.Env = []string{}
	cmd.Stdin, cmd.Stdout = input, output
	cmd.ExtraFiles = []*os.File{control, status, dir, lease, reader}
	// The supervisor and the guard's leader each lead a process group of their own. A signal to
	// the client's whole group then does not reach the supervisor, which ends the agent's group
	// when the control pipe closes with the client.
	cmd.SysProcAttr = guardProcessAttrs(handoff)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: execute the helper: %v", errGuardStart, err)
	}
	closeGuardFiles(reader)
	_, err = writer.Write(data)
	closeGuardFiles(writer)
	if err != nil {
		// An incomplete handoff cannot open the spawn gate.
		go func() { _ = cmd.Wait() }()
		return nil, fmt.Errorf("%w: write the guard handoff: %v", errGuardStart, err)
	}
	return cmd, nil
}

const (
	guardControlFD = 3
	guardStatusFD  = 4
	guardDirFD     = 5
	guardLeaseFD   = 6
	guardHandoffFD = 7
)

// GuardMain runs the private supervisor or group leader using inherited descriptors.
func GuardMain() int {
	var control, status, handoffStat unix.Stat_t
	if !guardPipeFD(guardControlFD, unix.O_RDONLY, &control) ||
		!guardPipeFD(guardStatusFD, unix.O_WRONLY, &status) ||
		!guardPipeFD(guardHandoffFD, unix.O_RDONLY, &handoffStat) ||
		control.Ino == status.Ino || control.Ino == handoffStat.Ino || status.Ino == handoffStat.Ino ||
		!isGuardPrivateFile(guardLeaseFD) {
		return 1
	}
	for fd := guardControlFD; fd <= guardHandoffFD; fd++ {
		unix.CloseOnExec(fd)
	}
	controlFile := os.NewFile(guardControlFD, "guard control")
	statusFile := os.NewFile(guardStatusFD, "guard status")
	dir := os.NewFile(guardDirFD, "guard directory")
	lease := os.NewFile(guardLeaseFD, "guard lease")
	handoffFile := os.NewFile(guardHandoffFD, "guard handoff")
	defer closeGuardFiles(controlFile, statusFile, dir, lease, handoffFile)

	var handoff guardHandoff
	data, err := io.ReadAll(io.LimitReader(handoffFile, guardHandoffLimit+1))
	closeGuardFiles(handoffFile)
	if err != nil || len(data) > guardHandoffLimit || json.Unmarshal(data, &handoff) != nil ||
		handoff.ParentPID <= 1 || handoff.ParentPID != os.Getppid() ||
		!filepath.IsAbs(handoff.JournalPath) || filepath.Clean(handoff.JournalPath) != handoff.JournalPath ||
		filepath.Ext(handoff.JournalPath) != ".json" || !validGuardLease(handoff.JournalPath, lease) {
		return 1
	}
	record, err := readGuardJournal(handoff.JournalPath)
	if err != nil || !record.pendingWithoutLaunch() || !record.matchesDirectory(dir) {
		// The supervisor can finish writing the guarded record before the
		// leader has entered this role.
		if !handoff.Leader || err != nil || record.Phase != guardGuarded || record.GroupGone ||
			record.GuardPID != os.Getpid() || record.SupervisorPID != handoff.ParentPID || !record.matchesDirectory(dir) {
			return 1
		}
	}
	if handoff.Leader {
		if group, err := unix.Getpgid(0); err != nil || group != os.Getpid() {
			return 1
		}
		return runGuardLeader(handoff, controlFile, statusFile, dir)
	}
	return superviseGuard(handoff, record, controlFile, statusFile, dir, lease)
}

func guardPipeFD(fd, direction int, stat *unix.Stat_t) bool {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	return err == nil && flags&unix.O_ACCMODE == direction &&
		unix.Fstat(fd, stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFIFO
}

func superviseGuard(handoff guardHandoff, record guardJournal, control, status, dir, lease *os.File) int {
	// A caught signal returns to its default disposition when the leader execs.
	// The supervisor leaves cleanup to the control pipe and the guard's exit.
	shutdownSignals := make(chan os.Signal, 1)
	// The quit signal, which a terminal sends on Control-backslash, is one of them (issue 1747).
	signal.Notify(shutdownSignals, unix.SIGINT, unix.SIGHUP, unix.SIGTERM, unix.SIGQUIT)
	defer signal.Stop(shutdownSignals)

	helper, err := os.Executable()
	if err != nil || !filepath.IsAbs(helper) {
		return 1
	}
	var gate, report guardPipe
	if openGuardPipes(&gate, &report) != nil {
		return 1
	}
	defer closeGuardFiles(gate.read, gate.write, report.read, report.write)
	handoff.Leader, handoff.ParentPID = true, os.Getpid()
	scope := nameGuardScope(handoff.Launch.Sandbox)
	startupLimit := cmp.Or(handoff.StartupLimit, guardStartupLimit)
	ctx, cancel := context.WithTimeout(context.Background(), startupLimit)
	cmd, err := startGuardHelper(ctx, helper, handoff, gate.read, report.write, dir, lease, os.Stdin, os.Stdout)
	cancel()
	if err != nil {
		return 1
	}
	closeGuardFiles(gate.read, report.write, os.Stdin, os.Stdout)

	pid := cmd.Process.Pid
	watch, closeWatch, err := watchGuardExit(pid)
	if err != nil {
		closeGuardFiles(gate.write)
		_ = cmd.Wait()
		return 1
	}
	defer closeWatch()
	group, supervisorStart, err := ownGuardGroup(pid)
	if err != nil {
		closeGuardFiles(gate.write)
		_ = cmd.Wait()
		return 1
	}
	record.Phase = guardGuarded
	record.SupervisorPID, record.SupervisorStartTime = os.Getpid(), supervisorStart
	record.GuardPID, record.GroupID = pid, group.identity.GroupID
	record.GuardStartTime, record.BootIdentity = group.identity.StartTime, group.identity.BootIdentity
	var outcome byte
	if writeGuardJournal(handoff.JournalPath, record) == nil {
		outcome = runGuardGate(control, status, gate.write, report.read, watch)
	}
	closeGuardFiles(gate.write)
	if beforeGuardTermination != nil {
		ctx, cancel := context.WithTimeout(context.Background(), startupLimit)
		_ = beforeGuardTermination(ctx)
		cancel()
	}
	if group.terminate(watch) != nil {
		return 1
	}
	memoryLimit, failedScope := scope.scopeEnd()
	record.MemoryLimit = memoryLimit
	record.GroupGone = true
	if !validGuardLease(handoff.JournalPath, lease) || writeGuardJournal(handoff.JournalPath, record) != nil {
		return 1
	}
	// The guard still owns the lease. Cleanup also runs when the caller has already exited.
	removeSandboxTemp(handoff.Launch)
	// Only now can the kernel reuse the leader's process identifier. On macOS
	// terminate reaped the leader already, and Wait only releases what is left.
	_ = cmd.Wait()
	if failedScope {
		scope.resetFailed()
	}
	if handoff.CommandFileLimit != 0 && outcome != guardAdapterExited {
		return guardCommandFailedExit
	}
	return 0
}

func runGuardGate(control, status, gate, report *os.File, watch func() (bool, error)) byte {
	if !writeGuardByte(status, guardPrepared) ||
		waitGuardMessage(control, nil, watch) != guardAllowSpawn ||
		!writeGuardByte(gate, guardAllowSpawn) {
		return 0
	}
	closeGuardFiles(gate)
	switch result := waitGuardMessage(control, report, watch); result {
	case guardAdapterFailed, guardAdapterWritable:
		writeGuardByte(status, result)
	case guardStarted:
		var message [3]byte
		message[0] = guardStarted
		if _, err := io.ReadFull(report, message[1:]); err != nil {
			return 0
		}
		if _, err := status.Write(message[:]); err == nil {
			return waitGuardMessage(control, report, watch)
		}
	}
	return 0
}

// The control pipe has priority over queued status bytes. A closed client
// connection can never authorize opening a gate that is still closed.
func waitGuardMessage(control, report *os.File, watch func() (bool, error)) byte {
	poll := []unix.PollFd{{Fd: int32(control.Fd()), Events: unix.POLLIN}}
	if report != nil {
		poll = append(poll, unix.PollFd{Fd: int32(report.Fd()), Events: unix.POLLIN})
	}
	for {
		_, err := unix.Poll(poll, int(guardPollInterval/time.Millisecond))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || poll[0].Revents&(unix.POLLHUP|unix.POLLERR|unix.POLLNVAL) != 0 {
			return 0
		}
		if poll[0].Revents&unix.POLLIN != 0 {
			return readGuardByte(control)
		}
		if report != nil && poll[1].Revents != 0 {
			if poll[1].Revents&unix.POLLIN != 0 {
				return readGuardByte(report)
			}
			return 0
		}
		if exited, err := watch(); err != nil || exited {
			return 0
		}
	}
}

func readGuardByte(file *os.File) byte {
	var data [1]byte
	if _, err := io.ReadFull(file, data[:]); err != nil {
		return 0
	}
	return data[0]
}

func writeGuardByte(file *os.File, message byte) bool {
	_, err := file.Write([]byte{message})
	return err == nil
}

func runGuardLeader(handoff guardHandoff, gate, status, dir *os.File) int {
	if readGuardByte(gate) != guardAllowSpawn {
		return 1
	}
	closeGuardFiles(gate)
	launch := handoff.Launch
	env, ok := guardEnvironment(handoff.Env, launch)
	methodEnv, methodOK := methodEnvironment(launch)
	if !ok || !methodOK || !validGuardLaunch(launch) || !hasManagedCodexHome(launch) || unix.Fchdir(int(dir.Fd())) != nil {
		writeGuardByte(status, guardAdapterFailed)
		return 1
	}
	members, err := openGuardLaunchMembers(launch)
	if err != nil {
		reason := byte(guardAdapterFailed)
		if errors.Is(err, errGuardAdapterWritable) {
			reason = guardAdapterWritable
		}
		writeGuardByte(status, reason)
		return 1
	}
	defer closeGuardLaunchMembers(members)
	cmd := exec.Command(launch.Program, launch.Args...)
	cmd.Env = append(withoutAgentEnvironmentDeclaration(env), methodEnv...)
	// A launch with a sandbox starts the adapter inside it (stage 2, part 12, rule 1).
	var plan *sandbox.Plan
	if launch.Sandbox != nil {
		var err error
		if cmd, plan, err = sandboxCommand(launch, cmd.Env, dir); err != nil {
			writeGuardByte(status, guardAdapterFailed)
			return 1
		}
		defer plan.Close()
	}
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	// A nil Stderr attaches the null device. A sign-in program writes its errors to its terminal.
	if handoff.Terminal {
		cmd.Stderr = os.Stdout
	}
	if beforeGuardAdapterStartForTest != nil {
		beforeGuardAdapterStartForTest()
	}
	if !capGuardFileSize(handoff.CommandFileLimit) || !guardLaunchMembersMatch(members) || cmd.Start() != nil {
		writeGuardByte(status, guardAdapterFailed)
		return 1
	}
	plan.Close()
	closeGuardFiles(os.Stdin, os.Stdout)
	var message [3]byte
	message[0] = guardStarted
	if plan != nil {
		var skipped uint16
		for i, folder := range launch.Sandbox.ReadOnlyFolders {
			if slices.Contains(plan.Skipped, folder) || slices.Contains(plan.Refused, folder) {
				skipped |= uint16(1) << i
			}
		}
		binary.LittleEndian.PutUint16(message[1:], skipped)
	}
	_, _ = status.Write(message[:])
	if err := cmd.Wait(); err != nil && handoff.CommandFileLimit != 0 {
		writeGuardByte(status, guardAdapterFailed)
	} else {
		writeGuardByte(status, guardAdapterExited)
	}
	return 0
}

// The guard leader sets both limits so the command and its children inherit the cap.
func capGuardFileSize(size uint64) bool {
	if size == 0 {
		return true
	}
	var limit unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_FSIZE, &limit) != nil {
		return false
	}
	limit.Cur = min(limit.Cur, size)
	limit.Max = min(limit.Max, size)
	return unix.Setrlimit(unix.RLIMIT_FSIZE, &limit) == nil
}

func validGuardLaunch(launch adapterLaunch) bool {
	if _, ok := launch.Members[launch.Program]; !ok {
		return false
	}
	if !validSandboxLaunch(launch) {
		return false
	}
	// A launch names a harness with a profile, or the empty name of Claude Code (stage 2, part 7,
	// rule 2).
	profile := harnessProfileOf(launch.Harness)
	if launch.Registry {
		return validRegistryLaunch(launch)
	}
	if profile == nil {
		return false
	}
	// A native program is the verified companion of Claude Code's adapter (interactive.go).
	if native := launch.Native; native != nil && (profile.name != claudeHarness ||
		launch.Program != launch.ClaudeOverride || native.KeyVariable != "" && native.KeyVariable != nativeKeyVariable) {
		return false
	}
	for _, override := range []string{launch.ClaudeOverride, launch.CodexOverride} {
		if override == "" {
			continue
		}
		if _, ok := launch.Members[override]; !ok {
			return false
		}
	}
	// The folder that the adapter finds first on its search path holds a verified ripgrep.
	if folder := launch.CodexSearchPath; folder != "" {
		if !profile.searchPath || !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
			return false
		}
		if _, ok := launch.Members[filepath.Join(folder, codexRipgrepName)]; !ok {
			return false
		}
	}
	// The harness folder and the token of a sign-in. A token belongs only to Claude Code.
	if signIn := launch.SignIn; signIn != nil {
		if signIn.Home != "" && (!filepath.IsAbs(signIn.Home) || filepath.Clean(signIn.Home) != signIn.Home) {
			return false
		}
		if signIn.ClaudeToken != "" && (!profile.signInToken || !validClaudeToken(signIn.ClaudeToken)) {
			return false
		}
		// The secrets of a start's tool servers (stage 2, part 10, rule 15e).
		if !validStartSecrets(signIn.Secrets) {
			return false
		}
	}
	for path := range launch.Members {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return false
		}
	}
	// A recorded cache identity belongs to a member whose bytes are also checked.
	for path := range launch.Identities {
		if _, ok := launch.Members[path]; !ok {
			return false
		}
	}
	return true
}

// AgentEnvironmentVariable names the entry of the runner's environment that declares the names of
// the owner's pairs of agent_environment, separated by spaces. The guard passes a declared name
// that the settings allow, and the guard's leader removes the entry before it starts the adapter.
const AgentEnvironmentVariable = "LGTM_AGENT_ENVIRONMENT"

// AgentEnvironment returns the owner's pairs with the entry that declares their names, for the
// runner's environment. It returns nil when the owner lists no pair.
func AgentEnvironment(pairs []string) []string {
	if len(pairs) == 0 {
		return nil
	}
	names := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		name, _, _ := strings.Cut(pair, "=")
		names = append(names, name)
	}
	return append(slices.Clone(pairs), AgentEnvironmentVariable+"="+strings.Join(names, " "))
}

// withoutAgentEnvironmentDeclaration returns the adapter's environment without the declaration.
func withoutAgentEnvironmentDeclaration(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		return strings.HasPrefix(entry, AgentEnvironmentVariable+"=")
	})
}

// guardEnvironment returns the adapter's environment: the fixed names below, and the owner's pairs
// that the runner's environment declares. The client's own environment, read when the runner
// gives none, declares nothing. The variables that the guard sets for a harness are always its
// own. The result keeps the declaration, so that the guard's leader passes the same list.
func guardEnvironment(source []string, launch adapterLaunch) ([]string, bool) {
	if box := launch.Sandbox; box != nil && box.GlobalChat {
		// The account selected for this session is supplied separately. No owner
		// configuration, search path, environment secret or forwarded socket.
		source = []string{"HOME=" + box.Home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "TERM=xterm-256color"}
	}
	if launch.Registry {
		return registryEnvironment(source, launch)
	}
	chosen := source != nil
	if source == nil {
		source = os.Environ()
	}
	declared := map[string]bool{}
	if chosen {
		for _, value := range source {
			if names, ok := strings.CutPrefix(value, AgentEnvironmentVariable+"="); ok {
				for _, name := range strings.Fields(names) {
					declared[name] = !config.RefusedAgentEnvironmentName(name)
				}
			}
		}
	}
	env := make([]string, 0, len(source)+4)
	for _, value := range source {
		key, val, found := strings.Cut(value, "=")
		if !found {
			continue
		}
		switch key {
		case "PATH":
			for _, entry := range filepath.SplitList(val) {
				if !filepath.IsAbs(entry) {
					return nil, false
				}
			}
			if val == "" {
				return nil, false
			}
		case "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TERM", "TMPDIR", "TMP", "TEMP", "TZ":
		case "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS":
			// The user's runtime folder and session bus, where a keyring and a socket live.
		case toolsTicketVariable, "LGTM_TOOLS_SECRET":
			// Only the runner's launch can supply a bootstrap ticket.
			continue
		case AgentEnvironmentVariable:
			if !chosen {
				continue
			}
		case "NO_BROWSER", "ENABLE_CLAUDEAI_MCP_SERVERS", "DISABLE_AUTOUPDATER":
			continue
		case "CLAUDE_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CODE_OAUTH_TOKEN",
			"CURSOR_CONFIG_DIR", "XDG_CONFIG_HOME", "CURSOR_API_KEY":
			// The harness folder and the token or key of a sign-in come only from the client's
			// launch, never from the service's environment (stage 2, part 6, rule 28, and part 7,
			// rule 19).
			continue
		case "APP_SERVER_LOGS":
			// The Codex adapter 2.12.1 writes a log file into this folder, and its first line holds
			// the whole of CODEX_CONFIG, including the launch ticket (issue 1850).
			continue
		default:
			if !strings.HasPrefix(key, "LC_") && !declared[key] {
				continue
			}
		}
		if strings.ContainsRune(value, 0) {
			return nil, false
		}
		env = append(env, value)
	}
	if launch.Sandbox != nil {
		env = sandboxEnvironment(env)
	}
	if launch.Harness == antigravityHarness {
		env = slices.DeleteFunc(env, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			return name == "AGY_CLI_FORCE_FILE_TOKEN_STORAGE" || name == "HOME" || name == "DBUS_SESSION_BUS_ADDRESS" || name == "SSH_AUTH_SOCK" ||
				strings.HasPrefix(name, "XDG_")
		})
	}
	if launch.Harness == cursorHarness {
		// These variables belong to the pinned runtime and its private credential store.
		env = slices.DeleteFunc(env, func(entry string) bool {
			name, _, _ := strings.Cut(entry, "=")
			switch name {
			case "AGENT_CLI_CREDENTIAL_STORE", "NODE_OPTIONS", "NODE_PATH", "NODE_COMPILE_CACHE", "NO_OPEN_BROWSER":
				return true
			}
			return false
		})
	}
	// The secrets of a start's tool servers come only from the client's launch (stage 2, part 10,
	// rule 15e).
	if launch.Harness != antigravityHarness {
		env = append(env, startSecretEnvironment(launch.SignIn)...)
	}
	// The fixed variables of the harness come from its profile. A harness without one gets none,
	// and never Claude Code's (stage 2, part 7, rules 1 and 2).
	profile := harnessProfileOf(launch.Harness)
	if profile == nil {
		return nil, false
	}
	if profile.searchPath {
		env = withCodexSearchPath(env, launch.CodexSearchPath)
	}
	if profile.toolTicketInEnvironment && launch.Tools != nil {
		env = append(env, toolsTicketVariable+"="+launch.Tools.Ticket)
	}
	if profile.environment != nil {
		env = append(env, profile.environment(launch)...)
	}
	return env, true
}

type guardLaunchMember struct {
	file *os.File
	stat unix.Stat_t
}

func openGuardLaunchMembers(launch adapterLaunch) (map[string]guardLaunchMember, error) {
	members := make(map[string]guardLaunchMember, len(launch.Members))
	for path, digest := range launch.Members {
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			closeGuardLaunchMembers(members)
			return nil, errGuardAdapter
		}
		file := os.NewFile(uintptr(fd), path)
		var stat unix.Stat_t
		members[path] = guardLaunchMember{file: file}
		if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG ||
			(stat.Uid != 0 && int(stat.Uid) != os.Geteuid()) ||
			((path == launch.Program || path == launch.ClaudeOverride || path == launch.CodexOverride) && stat.Mode&0o111 == 0) {
			closeGuardLaunchMembers(members)
			return nil, errGuardAdapter
		}
		if stat.Mode&0o022 != 0 {
			closeGuardLaunchMembers(members)
			return nil, errGuardAdapterWritable
		}
		// The cache verified this file. A replacement with the same bytes is another file.
		if identity, ok := launch.Identities[path]; ok && (uint64(stat.Dev) != identity.Device || stat.Ino != identity.Inode) {
			closeGuardLaunchMembers(members)
			return nil, errGuardAdapter
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, file); err != nil || [sha256.Size]byte(hash.Sum(nil)) != digest {
			closeGuardLaunchMembers(members)
			return nil, errGuardAdapter
		}
		members[path] = guardLaunchMember{file: file, stat: stat}
	}
	return members, nil
}

func closeGuardLaunchMembers(members map[string]guardLaunchMember) {
	for _, member := range members {
		_ = member.file.Close()
	}
}

func guardLaunchMembersMatch(members map[string]guardLaunchMember) bool {
	for path, member := range members {
		var named unix.Stat_t
		if unix.Lstat(path, &named) != nil || named.Dev != member.stat.Dev || named.Ino != member.stat.Ino ||
			named.Mode != member.stat.Mode || named.Size != member.stat.Size ||
			named.Mtim != member.stat.Mtim || named.Ctim != member.stat.Ctim {
			return false
		}
	}
	return true
}

type guardProcessInfo struct {
	parent int
	group  int
	start  uint64
	exited bool
}

func nativeGuardIdentity(pid int) (guardIdentity, error) {
	process, err := nativeGuardProcess(pid)
	if err != nil || process.start == 0 || process.group <= 0 {
		return guardIdentity{}, errGuardUnproved
	}
	boot, err := nativeGuardBoot()
	if err != nil {
		return guardIdentity{}, errGuardUnproved
	}
	return guardIdentity{StartTime: process.start, BootIdentity: boot, GroupID: process.group}, nil
}

// Only the supervisor can construct this authority, from its own direct child.
type ownedGuardGroup struct {
	pid      int
	identity guardIdentity
}

func ownGuardGroup(pid int) (ownedGuardGroup, uint64, error) {
	supervisor, err := nativeGuardProcess(os.Getpid())
	if err != nil || pid <= 1 || supervisor.group <= 0 || supervisor.group == pid || supervisor.start == 0 {
		return ownedGuardGroup{}, 0, errGuardUnproved
	}
	actualGroup, err := unix.Getpgid(pid)
	if err != nil || actualGroup != pid {
		return ownedGuardGroup{}, 0, errGuardUnproved
	}
	process, err := nativeGuardProcess(pid)
	if err != nil || process.parent != os.Getpid() || process.group != pid || process.start == 0 {
		return ownedGuardGroup{}, 0, errGuardUnproved
	}
	boot, err := nativeGuardBoot()
	if err != nil {
		return ownedGuardGroup{}, 0, errGuardUnproved
	}
	return ownedGuardGroup{pid, guardIdentity{process.start, boot, pid}}, supervisor.start, nil
}

func (group ownedGuardGroup) signal(signal unix.Signal) error {
	return group.signalBy(signal, time.Now().Add(guardKillLimit))
}

// errGuardSignalRefused is the answer for a group that still refused a signal
// at the deadline while a census could not show it gone.
var errGuardSignalRefused = fmt.Errorf("%w: the group refused the signal", errGuardUnproved)

// errGuardDeadline is the answer for an observation that did not end before
// the deadline. Its result is not accepted, even when it arrives later.
var errGuardDeadline = fmt.Errorf("%w: the observation did not end before the deadline", errGuardUnproved)

// guardKernel holds the kernel calls of one signal decision or teardown. They
// are read from the seams once, by the caller, so an observation that the
// supervisor stopped waiting for reads no seam afterwards.
type guardKernel struct {
	kill   func(int, unix.Signal) error
	census func(int) ([]guardMember, error)
	// refusesZombies marks the kernel of macOS. It also selects that kernel's
	// proof of absence, which terminateAfterReap explains.
	refusesZombies bool
	finalHook      func(bool, error) (bool, error)
}

func currentGuardKernel() guardKernel {
	return guardKernel{
		kill: guardKill, census: guardCensus, refusesZombies: guardZombieGroupRefusesSignal,
		finalHook: guardFinalCensusForTest,
	}
}

// signalBy sends signal to the whole group. It returns nil once the kernel
// delivered it, or once two censuses show no live member. It does not prove
// that the group is gone; only terminate does.
func (group ownedGuardGroup) signalBy(signal unix.Signal, deadline time.Time) error {
	return group.signalWith(currentGuardKernel(), signal, deadline, deadline)
}

// signalWith retries a refused signal until retryUntil. Each observation must
// end before bound.
//
// macOS answers EPERM, not ESRCH, when every member of the group has exited
// and waits to be reaped. The leader stays a zombie until the supervisor reaps
// it, so on macOS a SIGKILL after the leader's exit always meets this answer.
// macOS gives the same answer while the last member is still exiting, and when
// it missed a member that was forked while it collected its targets. The error
// alone proves nothing, because a real refusal by a live member gives the same
// answer. So the refusal counts as delivered only when guardGroupGone shows no
// live member, and the supervisor signals again until then or until retryUntil.
// Linux delivers a signal to a group of zombies, so there an EPERM stays a
// failure.
func (group ownedGuardGroup) signalWith(kernel guardKernel, signal unix.Signal, retryUntil, bound time.Time) error {
	for {
		done, err := observeGuardActing(bound, func(due func() bool) (bool, error) {
			if !group.authentic() {
				return false, errGuardUnproved
			}
			if !due() {
				return false, errGuardDeadline
			}
			refused, err := kernel.deliver(group.pid, signal)
			if err != nil || !refused {
				return err == nil, err
			}
			gone, err := guardGroupGone(kernel.census, group.pid)
			return err == nil && gone, nil
		})
		switch {
		case errors.Is(err, errGuardDeadline):
			return errGuardSignalRefused
		case err != nil:
			return errGuardUnproved
		case done:
			return nil
		}
		if !sleepGuardPoll(retryUntil) {
			return errGuardSignalRefused
		}
	}
}

// authentic checks that the leader is still the supervisor's own child from this boot.
func (group ownedGuardGroup) authentic() bool {
	if group.pid <= 1 || group.identity.GroupID != group.pid {
		return false
	}
	process, err := nativeGuardProcess(group.pid)
	if err != nil || process.parent != os.Getpid() || process.group != group.pid || process.start != group.identity.StartTime {
		return false
	}
	boot, err := nativeGuardBoot()
	return err == nil && boot == group.identity.BootIdentity
}

// deliver sends one signal to the group. It reports a refusal of the kind that
// macOS gives for members that exited, and fails on every other error.
func (kernel guardKernel) deliver(group int, signal unix.Signal) (bool, error) {
	err := kernel.kill(-group, signal)
	switch {
	case err == nil || errors.Is(err, unix.ESRCH):
		return false, nil
	case kernel.refusesZombies && errors.Is(err, unix.EPERM):
		return true, nil
	default:
		return false, errGuardUnproved
	}
}

// observeGuardBy runs one observation of the kernel that does not act on a
// process; see observeGuardActing.
func observeGuardBy[T any](deadline time.Time, observe func() (T, error)) (T, error) {
	return observeGuardActing(deadline, func(func() bool) (T, error) { return observe() })
}

// observeGuardActing runs one observation of the kernel and waits for it until
// the absolute deadline. It starts no observation after the deadline and
// accepts no result that arrives after it. A kernel call that waits for a
// process in transition can take long; the supervisor then answers within its
// budget, and the abandoned call ends with the supervisor's process.
//
// An abandoned observation must not act after the supervisor answered. So the
// observation receives due, which reports whether the deadline has not passed
// and the supervisor still waits. The observation asks it right before every
// signal and every reap, and so after every census or watch that can block.
func observeGuardActing[T any](deadline time.Time, observe func(due func() bool) (T, error)) (T, error) {
	var zero T
	if !time.Now().Before(deadline) {
		return zero, errGuardDeadline
	}
	waiting, stop := context.WithDeadline(context.Background(), deadline)
	defer stop()
	due := func() bool { return waiting.Err() == nil && time.Now().Before(deadline) }
	type answer struct {
		value T
		err   error
	}
	answers := make(chan answer, 1)
	go func() {
		if !due() {
			answers <- answer{zero, errGuardDeadline}
			return
		}
		value, err := observe(due)
		answers <- answer{value, err}
	}()
	select {
	case got := <-answers:
		if !time.Now().Before(deadline) {
			return zero, errGuardDeadline
		}
		return got.value, got.err
	case <-waiting.Done():
		return zero, errGuardDeadline
	}
}

// sleepGuardPoll waits one poll interval, or less when the deadline is nearer.
// It reports false when the deadline has passed.
func sleepGuardPoll(deadline time.Time) bool {
	left := time.Until(deadline)
	if left <= 0 {
		return false
	}
	time.Sleep(min(guardPollInterval, left))
	return true
}

// These are seams for the tests of the signal decision. The tests replace them
// to stub the kernel's answer and to give Linux the answer of macOS.
var (
	guardKill                     = unix.Kill
	guardZombieGroupRefusesSignal = runtime.GOOS == "darwin"
)

// terminate ends the group and proves it gone within guardCleanupLimit. One
// budget covers the polite signal, its grace, every kill sweep and the final
// observation, so the supervisor answers before the client stops waiting.
func (group ownedGuardGroup) terminate(watch func() (bool, error)) error {
	return group.terminateBy(watch, time.Now().Add(guardCleanupLimit))
}

// terminateBy ends the group and proves it gone. Every observation ends before
// deadline, or the teardown is unproved.
//
// A census lists the members of a group first and reads each one afterwards.
// It can therefore omit a member that was forked while it ran, and two
// censuses can omit one each and still agree. A census proves absence only
// where no member can be created after a sweep, and the two kernels differ
// there.
//
// Linux delivers a group signal atomically with respect to fork. The sender
// holds the task list while it signals every member, and a fork that has not
// attached its child yet is cancelled by the parent's pending kill. After a
// delivered SIGKILL the group can only shrink, so a census that starts after
// it and finds no live member is complete. The supervisor holds the leader as
// an unreaped zombie until the proof is durable, as the plan requires.
//
// macOS collects a group's members first and signals them afterwards, so a
// member can fork a child that the sweep misses and exit. No census closes
// that gap; see terminateAfterReap.
func (group ownedGuardGroup) terminateBy(watch func() (bool, error), deadline time.Time) error {
	kernel := currentGuardKernel()
	grace := time.Now().Add(guardTermGrace)
	if deadline.Before(grace) {
		grace = deadline
	}
	// The polite signal may meet a refusal for the whole grace. The kill sweeps
	// that follow decide the outcome.
	if err := group.signalWith(kernel, unix.SIGTERM, grace, deadline); err != nil && !errors.Is(err, errGuardSignalRefused) {
		return errGuardUnproved
	}
	for time.Now().Before(grace) {
		ended, err := observeGuardBy(deadline, func() (bool, error) {
			return group.exitedWithoutLiveMember(kernel, watch)
		})
		if err != nil {
			return errGuardUnproved
		}
		if ended || !sleepGuardPoll(grace) {
			break
		}
	}
	if kernel.refusesZombies {
		return group.terminateAfterReap(kernel, watch, deadline)
	}

	// Sweep the entire group again before every census. Only a census after a
	// delivered kill counts.
	for {
		gone, err := observeGuardActing(deadline, func(due func() bool) (bool, error) {
			if !group.authentic() {
				return false, errGuardUnproved
			}
			if !due() {
				return false, errGuardDeadline
			}
			if _, err := kernel.deliver(group.pid, unix.SIGKILL); err != nil {
				return false, err
			}
			exited, err := watch()
			if err != nil {
				return false, errGuardUnproved
			}
			if !exited {
				return false, nil
			}
			members, err := kernel.census(group.pid)
			live := err != nil || guardCensusHasLiveMember(members)
			if kernel.finalHook != nil {
				live, err = kernel.finalHook(live, err)
			}
			return err == nil && !live, nil
		})
		if err != nil {
			return errGuardUnproved
		}
		if gone {
			return nil
		}
		if !sleepGuardPoll(deadline) {
			return errGuardUnproved
		}
	}
}

// terminateAfterReap proves a group gone on the kernel of macOS, from the
// kernel's own answer rather than from a census.
//
// A group signal answers ESRCH only when the kernel finds no member at all,
// zombies included: the lookup of a group refuses one whose member list is
// empty. A forked child joins its parent's group while the parent is still a
// member, and a member leaves its group only when it is reaped. 64-bit macOS
// has only the standard kill, which answers EPERM, not ESRCH, for a group that
// exists but has no member it could signal. So ESRCH proves that the group is
// gone. Signal 0 takes the same lookup and delivers nothing.
//
// The zombie leader is a member, so the supervisor must reap it before the
// kernel can answer ESRCH. Until then it sweeps the held group with SIGKILL;
// the held leader keeps the group, and so its number, in existence. A census
// decides when to reap: once the leader exited and a census lists no live
// member.
//
// After the reap the number is no longer held. The group may empty, and the
// kernel may then give the number to a new group at once, because it hands
// out process identifiers from a cursor that can be close to this number.
// Nothing authenticates a member of the group once its leader is gone. So the
// supervisor sends no signal that can deliver after the reap. It only probes
// the group with signal 0 until the kernel answers ESRCH. Any other answer
// leaves the teardown unproved at the deadline: a member that every census
// missed, a member that is a zombie whose parent has not reaped it, or a new
// group with the same number.
//
// The proof is written after the leader was reaped. A supervisor that dies in
// between leaves the record without proof, and recovery on the same boot
// stays unproved without signalling anything.
func (group ownedGuardGroup) terminateAfterReap(kernel guardKernel, watch func() (bool, error), deadline time.Time) error {
	for {
		reaped, err := observeGuardActing(deadline, func(due func() bool) (bool, error) {
			if !group.authentic() {
				return false, errGuardUnproved
			}
			if !due() {
				return false, errGuardDeadline
			}
			if _, err := kernel.deliver(group.pid, unix.SIGKILL); err != nil {
				return false, err
			}
			ended, err := group.exitedWithoutLiveMember(kernel, watch)
			if err != nil || !ended {
				return false, err
			}
			if !due() {
				return false, errGuardDeadline
			}
			return reapGuardLeader(group.pid)
		})
		if err != nil {
			return errGuardUnproved
		}
		if reaped {
			break
		}
		if !sleepGuardPoll(deadline) {
			return errGuardUnproved
		}
	}
	for {
		absent, err := observeGuardBy(deadline, func() (bool, error) {
			return kernel.groupAbsent(group.pid)
		})
		if err != nil {
			return errGuardUnproved
		}
		if absent {
			return nil
		}
		if !sleepGuardPoll(deadline) {
			return errGuardUnproved
		}
	}
}

// exitedWithoutLiveMember reports whether the leader exited and one census
// lists no live member. It decides when the grace ends and when to reap the
// leader; it proves nothing. A census that fails decides not yet.
func (group ownedGuardGroup) exitedWithoutLiveMember(kernel guardKernel, watch func() (bool, error)) (bool, error) {
	exited, err := watch()
	if err != nil || !exited {
		return false, err
	}
	members, err := kernel.census(group.pid)
	return err == nil && !guardCensusHasLiveMember(members), nil
}

// reapGuardLeader reaps the exited leader without waiting. It reports false
// when the leader has not exited yet.
func reapGuardLeader(pid int) (bool, error) {
	for {
		var status unix.WaitStatus
		reaped, err := unix.Wait4(pid, &status, unix.WNOHANG, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false, errGuardUnproved
		}
		return reaped == pid, nil
	}
}

// groupAbsent probes the group with signal 0 after its leader was reaped, and
// reports whether the kernel answered that the group has no member. Signal 0
// delivers nothing, so the probe cannot reach a new group that took the
// number. Any other answer, a refusal or a success included, means that a
// group with this number still has a member.
func (kernel guardKernel) groupAbsent(group int) (bool, error) {
	err := kernel.kill(-group, 0)
	if err != nil && !errors.Is(err, unix.ESRCH) && !errors.Is(err, unix.EPERM) {
		return false, errGuardUnproved
	}
	live := !errors.Is(err, unix.ESRCH)
	if kernel.finalHook != nil {
		live, err = kernel.finalHook(live, nil)
		return err == nil && !live, nil
	}
	return !live, nil
}

// This is a stub of the test writer for the barrier after hashing and before the last identity check.
var beforeGuardAdapterStartForTest func()

// This is a stub of the test writer for the supervisor's final live-member observation.
// On macOS the final observation is the kernel's answer to the probe of the group after the leader was reaped.
var guardFinalCensusForTest func(bool, error) (bool, error)
