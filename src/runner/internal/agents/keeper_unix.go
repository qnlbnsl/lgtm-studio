//go:build !windows

package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
)

const keeperSocketLimit = len(unix.RawSockaddrUnix{}.Path)

func openRunnerCheckout(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY, 0)
}

// KeeperMain runs the keeper of one agent with the descriptors that the runner passed.
func KeeperMain() int {
	var handoffStat, statusStat unix.Stat_t
	if !guardPipeFD(keeperHandoffFD, unix.O_RDONLY, &handoffStat) ||
		!guardPipeFD(keeperStatusFD, unix.O_WRONLY, &statusStat) || !isGuardPrivateFile(keeperLeaseFD) {
		return 1
	}
	for fd := keeperHandoffFD; fd <= keeperStatusFD; fd++ {
		unix.CloseOnExec(fd)
	}
	handoffFile := os.NewFile(keeperHandoffFD, "keeper handoff")
	lease := os.NewFile(keeperLeaseFD, "keeper lease")
	status := os.NewFile(keeperStatusFD, "keeper status")
	data, err := io.ReadAll(io.LimitReader(handoffFile, keeperHandoffLimit+1))
	closeGuardFiles(handoffFile)
	var handoff keeperHandoff
	if err != nil || len(data) > keeperHandoffLimit || json.Unmarshal(data, &handoff) != nil ||
		!filepath.IsAbs(handoff.Checkout) || filepath.Clean(handoff.Checkout) != handoff.Checkout {
		writeKeeperRefusal(status, errors.New("invalid keeper handoff"))
		closeGuardFiles(lease, status)
		return 1
	}
	// The session names the folder by its path, so the descriptor carries it.
	dir := os.NewFile(keeperDirFD, handoff.Checkout)
	k, err := openKeeper(handoff, lease, dir)
	if err != nil {
		writeKeeperRefusal(status, err)
		closeGuardFiles(lease, dir, status)
		return 1
	}
	if !writeGuardByte(status, keeperReady) {
		closeGuardFiles(status)
		k.close()
		return 1
	}
	closeGuardFiles(status)
	return k.run()
}

// spawnKeeper starts the keeper of a prepared start and attaches to it.
func (r *Runner) spawnKeeper(ctx context.Context, l *lead, request *linkv1.StartAgent, launch adapterLaunch) (_ *keeperLink, failure error) {
	defer func() {
		if failure != nil && r.opts.Logger != nil {
			r.opts.Logger.Warn("Keeper launch refused", "start_id", l.id, "cause", failure)
		}
	}()
	helper := r.opts.HelperExecutable
	if helper == "" {
		var err error
		helper, err = os.Executable()
		if err != nil {
			return nil, fmt.Errorf("%w: find the runner executable: %v", errKeeperStart, err)
		}
	}
	if !filepath.IsAbs(helper) {
		return nil, fmt.Errorf("%w: the helper path must be absolute", errKeeperStart)
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("%w: encode the start request: %v", errRunnerCommand, err)
	}
	dir := r.keeperDir(l.id)
	if err := os.RemoveAll(dir); err != nil {
		return nil, fmt.Errorf("%w: clear the keeper state folder: %v", errGuardJournal, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("%w: create the keeper state folder: %v", errGuardJournal, err)
	}
	socketDir, err := os.MkdirTemp(keeperSocketBase(), keeperSocketPrefix)
	if err != nil {
		return nil, fmt.Errorf("%w: create the private socket folder: %v", errKeeperStart, err)
	}
	started := false
	defer func() {
		if !started {
			removeKeeperSockets(socketDir)
		}
	}()
	if !validKeeperSocketDir(socketDir) {
		return nil, fmt.Errorf("%w: the socket paths exceed the platform limit", errKeeperStart)
	}
	path := r.journalPath(l.id)
	lease, err := openGuardLease(path, false)
	if err != nil {
		return nil, fmt.Errorf("%w: open the keeper lease: %v", errGuardJournal, err)
	}
	defer lease.Close()
	if err := lockGuardLease(ctx, lease); err != nil {
		return nil, guardStartupError(ctx, fmt.Errorf("%w: lock the keeper lease: %v", errGuardJournal, err))
	}
	r.mu.Lock()
	checkout, roots := l.checkout, l.roots
	r.mu.Unlock()
	handoff := keeperHandoff{
		MachineID: r.opts.MachineID,
		ParentPID: os.Getpid(), JournalPath: path, Dir: dir, Request: encoded, StartID: l.id,
		Launch: launch, Env: r.opts.Env, RunID: l.run, Workspace: r.opts.Workspace,
		Checkout: checkout.Path, Branch: checkout.Branch, Unborn: checkout.Unborn, Roots: roots,
		StartupLimit: r.opts.GuardStartupLimit, RunnerWait: r.opts.KeeperClientWait, SocketDir: socketDir,
		Checkpoints: r.opts.Checkpoint != nil, Attachments: r.attachmentsRoot(),
		TerminalRecords: r.nativeTerminalRecords(),
	}
	if request.GetGlobalChat() {
		handoff.Env, handoff.Workspace, handoff.Attachments, handoff.TerminalRecords = nil, "", "", ""
	}
	if startToolScope(request).repositoryChat {
		handoff.PromotionGit = worktreeGit()
		ledger, err := openPromotionLedger(r.opts.StateDir, l.agent, checkout)
		if err != nil || ledger.recoverInterrupted(ctx) && ledger.save() != nil {
			return nil, errPromotionEvidence
		}
	}
	if r.opts.Secrets != nil {
		// The keeper starts with the filter's secrets (issue 1876).
		handoff.Secrets = r.filterSecrets()
	}
	data, err := json.Marshal(handoff)
	if err == nil && len(data) > keeperHandoffLimit {
		// The secrets that do not fit travel in the Attach and in frames after it.
		handoff.Secrets = nil
		data, err = json.Marshal(handoff)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: encode the keeper handoff: %v", errKeeperStart, err)
	}
	if len(data) > keeperHandoffLimit {
		return nil, fmt.Errorf("%w: the handoff exceeds the size limit", errKeeperStart)
	}
	// A later runner reads the start's command when it moves the agent onto its own build.
	if err := r.writeStartRequest(l.id, encoded); err != nil {
		return nil, fmt.Errorf("%w: save the start request: %v", errGuardJournal, err)
	}
	var handoffPipe, status guardPipe
	if err := openGuardPipes(&handoffPipe, &status); err != nil {
		return nil, fmt.Errorf("%w: open the keeper pipes: %v", errKeeperStart, err)
	}
	defer closeGuardFiles(handoffPipe.read, handoffPipe.write, status.read, status.write)
	cmd := exec.Command(helper, KeeperRole)
	cmd.Env = []string{}
	if r.opts.Env == nil && !request.GetGlobalChat() {
		// An agent supervisor without its own environment gives the agent the runner's, as a guard does.
		cmd.Env = os.Environ()
	}
	cmd.ExtraFiles = []*os.File{handoffPipe.read, lease, checkout.Dir, status.write}
	if log := openKeeperLog(r.opts.KeeperLog); log != nil {
		// The keeper writes its log to a file of the runner's state folder (issue 1819), which no
		// parent of the runner waits on.
		defer log.Close()
		cmd.Stderr = log
	}
	// The keeper leads a session of its own. Neither a hangup of the runner's terminal nor a signal
	// to the runner's process group reaches it.
	cmd.SysProcAttr = &unix.SysProcAttr{Setsid: true}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, guardStartupError(ctx, fmt.Errorf("%w: execute the helper: %v", errKeeperStart, err))
	}
	closeGuardFiles(handoffPipe.read, status.write, lease)
	go func() { _ = cmd.Wait() }()
	fail := func(err error) (*keeperLink, error) {
		// A keeper that started but could not be attached ends with its agent: the supervisor of
		// its guard sees its control pipe close.
		_ = cmd.Process.Kill()
		return nil, guardStartupError(ctx, err)
	}
	_, err = handoffPipe.write.Write(data)
	closeGuardFiles(handoffPipe.write)
	if err != nil {
		return fail(fmt.Errorf("%w: write the handoff: %v", errKeeperStart, err))
	}
	cancelRead := context.AfterFunc(ctx, func() { _ = status.read.Close() })
	defer cancelRead()
	ready := readGuardByte(status.read)
	if ready == keeperRefused {
		cause, _ := io.ReadAll(io.LimitReader(status.read, keeperRefusalLimit))
		return fail(fmt.Errorf("%w: %s", errKeeperStart, cause))
	}
	if ready != keeperReady {
		return fail(fmt.Errorf("%w: the helper exited before it was ready", errKeeperStart))
	}
	record, err := readGuardJournal(path)
	if err != nil || !record.kept() || record.Phase != guardKept || record.KeeperPID != cmd.Process.Pid {
		return fail(fmt.Errorf("%w: the keeper did not record its launch", errGuardJournal))
	}
	r.mu.Lock()
	l.record = record
	r.mu.Unlock()
	link, err := r.attachKeeperAfter(ctx, record, handoff.Secrets, true)
	if err != nil {
		// A ready keeper starts its agent before a runner attaches.
		r.mu.Lock()
		l.loseStartLocked()
		r.mu.Unlock()
		return fail(fmt.Errorf("attach to the new keeper: %w", err))
	}
	started = true
	return link, nil
}

// attachKeeper connects to the keeper of a record and reads its Attached.
// endKeeperProcess sends SIGTERM to the keeper of a record when the process is still that keeper.
// The keeper then ends its agent as a stop does.
func endKeeperProcess(record guardJournal) bool {
	identity, err := nativeGuardIdentity(record.KeeperPID)
	if err != nil || identity.StartTime != record.KeeperStartTime || identity.BootIdentity != record.KeeperBoot {
		return false
	}
	return unix.Kill(record.KeeperPID, unix.SIGTERM) == nil
}
