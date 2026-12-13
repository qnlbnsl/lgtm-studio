package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	"golang.org/x/sys/unix"
)

const (
	guardPendingLaunch  = "pending_launch"
	guardGuarded        = "guarded"
	guardCleanupPending = "cleanup_pending"
	guardRefused        = "refused"
	// guardKept is the phase of a start whose keeper holds the session. The keeper writes it, with
	// its own identity and secret, before it starts the agent.
	guardKept         = "kept"
	guardJournalLimit = 64 << 10
	guardPollInterval = 20 * time.Millisecond
	// guardLeaseRetry is the pause between two tries of a lease's lock that a short-lived copy holds.
	guardLeaseRetry = time.Millisecond
	// guardLeaseWait bounds how long a journal write waits for such a copy to let go of the lock.
	guardLeaseWait = 2 * time.Second
)

var errGuardJournal = errors.New("runner: guard journal is unavailable")

// errGuardFileReplaced is a journal error for a private file that lost its
// last link after it was opened.
var errGuardFileReplaced = fmt.Errorf("%w: the file was replaced after it was opened", errGuardJournal)
var errGuardUnproved = errors.New("runner: process group exit is unconfirmed")

// EarlierAgentRunning is the error of a recovery that found an earlier agent of this machine
// still running: its supervisor is gone, and its recorded process group still has a member. The
// client names it in its output and exits, and the folder stays held. It wraps errGuardUnproved.
type EarlierAgentRunning struct {
	AgentID string
	StartID string
	// Group is the number of the agent's process group.
	Group int
}

func (e *EarlierAgentRunning) Error() string {
	return fmt.Sprintf("An earlier agent of this machine still runs: agent %s, start %s, process group %d.",
		e.AgentID, e.StartID, e.Group)
}

func (e *EarlierAgentRunning) Unwrap() error { return errGuardUnproved }

func earlierAgentRunning(record guardJournal) error {
	return &EarlierAgentRunning{AgentID: record.AgentID, StartID: record.StartID, Group: record.GroupID}
}

type guardIdentity struct {
	StartTime    uint64
	BootIdentity string
	GroupID      int
}

type guardJournal struct {
	AgentID             string          `json:"agent_id"`
	StartID             string          `json:"start_id"`
	RunID               string          `json:"run_id"`
	Phase               string          `json:"phase"`
	SupervisorPID       int             `json:"supervisor_pid"`
	SupervisorStartTime uint64          `json:"supervisor_start_time"`
	GuardPID            int             `json:"guard_pid"`
	GroupID             int             `json:"group_id"`
	GuardStartTime      uint64          `json:"guard_start_time"`
	BootIdentity        string          `json:"boot_identity"`
	CheckoutPath        string          `json:"checkout_path"`
	GlobalChatID        string          `json:"global_chat_id,omitempty"`
	Device              uint64          `json:"device"`
	Inode               uint64          `json:"inode"`
	Unborn              bool            `json:"unborn"`
	FirstCommit         *string         `json:"first_commit,omitempty"`
	ReleaseReason       json.RawMessage `json:"release_reason,omitempty"`
	GroupGone           bool            `json:"group_gone,omitempty"`
	MemoryLimit         bool            `json:"memory_limit,omitempty"`

	// GitIdentity is the Git association of the checkout that the start saw, and CheckoutBoot is
	// the boot of the machine when the start saw it and its device numbers. A release after a
	// restart of the client requires the identity (issue 1783).
	GitIdentity  *folders.GitIdentity `json:"git_identity,omitempty"`
	CheckoutBoot string               `json:"checkout_boot,omitempty"`

	// The keeper of the start. KeeperDir holds the keeper's socket and the journal of its guard.
	KeeperPID       int    `json:"keeper_pid,omitempty"`
	KeeperStartTime uint64 `json:"keeper_start_time,omitempty"`
	KeeperBoot      string `json:"keeper_boot,omitempty"`
	KeeperSecret    string `json:"keeper_secret,omitempty"`
	KeeperDir       string `json:"keeper_dir,omitempty"`
	// KeeperSocket is the keeper's socket, in a short private folder outside the state folder.
	KeeperSocket string `json:"keeper_socket,omitempty"`
	// Worktree says that the start asked for a worktree of its own, which the release removes when
	// it is clean. SharedClaimAgent is the agent whose claim the start shares. A client that attaches
	// to the start after a restart reads both.
	Worktree         bool   `json:"worktree,omitempty"`
	SharedClaimAgent string `json:"shared_claim_agent,omitempty"`
	// Requests is the highest number of a request that an earlier keeper of the start reported.
	// A keeper writes it when it hands its agent over, and the session of the next keeper numbers
	// its requests after it, so that a number stays unique within the start.
	Requests uint64 `json:"requests,omitempty"`
	// PendingBoot is the boot identity of the machine when the client wrote the pending record of
	// a start or of a handover. A record that names no process yet proves by it that the machine
	// restarted since (finding m2 of the conformance review of full survival).
	PendingBoot string `json:"pending_boot,omitempty"`
	// Handover says that the record belongs to the keeper of the current build that takes over a
	// start that had started. Its start's end is therefore never one before the start.
	Handover bool `json:"handover,omitempty"`
	// HandedSession is the session that the start's keeper handed over. The keeper writes it under
	// its lease before it names the session to the client, and the pending record of the keeper of
	// the current build replaces the record.
	HandedSession string `json:"handed_session,omitempty"`
}

// handoverInterrupted reports whether the record is of a handover that no keeper of the current
// build took over: the record of the keeper that handed over, or the pending record of the keeper
// that would take over, which never launched. Such a handover failed, and its agent ends with
// "client updated" (finding m2 of the second conformance review of full survival).
func (r guardJournal) handoverInterrupted() bool {
	return r.HandedSession != "" || r.Handover && r.pendingWithoutLaunch()
}

// kept reports whether a keeper wrote the record.
func (r guardJournal) kept() bool {
	return r.KeeperPID > 1 && r.KeeperStartTime > 0 && r.KeeperBoot != "" && r.KeeperDir != "" && r.KeeperSocket != ""
}

func (r guardJournal) pendingWithoutLaunch() bool {
	return r.Phase == guardPendingLaunch && !r.GroupGone && r.noProcessIdentity()
}

func (r guardJournal) noProcessIdentity() bool {
	return r.SupervisorPID == 0 && r.SupervisorStartTime == 0 &&
		r.GuardPID == 0 && r.GroupID == 0 && r.GuardStartTime == 0 && r.BootIdentity == "" && r.KeeperPID == 0
}

func (r guardJournal) hasProcessIdentity() bool {
	return r.SupervisorPID > 1 && r.GuardPID > 1 && r.SupervisorPID != r.GuardPID &&
		r.GroupID == r.GuardPID && r.SupervisorStartTime > 0 && r.GuardStartTime > 0 && r.BootIdentity != ""
}

func (r guardJournal) matchesDirectory(dir *os.File) bool {
	var stat unix.Stat_t
	return dir != nil && unix.Fstat(int(dir.Fd()), &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		r.Device == uint64(stat.Dev) && r.Inode == stat.Ino
}

// matchesCheckout is matchesDirectory for a release after a restart of the client. After a
// restart of the machine since the start, a device number may have changed, and the inode alone
// identifies the folder.
func (r guardJournal) matchesCheckout(dir *os.File) bool {
	if r.devicesKept() {
		return r.matchesDirectory(dir)
	}
	var stat unix.Stat_t
	return dir != nil && unix.Fstat(int(dir.Fd()), &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFDIR &&
		r.Inode == stat.Ino
}

// devicesKept says whether the recorded device numbers still hold: the machine has not restarted
// since the start saw its checkout. A boot that cannot be read keeps them.
func (r guardJournal) devicesKept() bool {
	boot, err := nativeGuardBoot()
	return r.CheckoutBoot == "" || err != nil || boot == r.CheckoutBoot
}

// Keep the lock on a separate inode when replacing the journal record.
func openGuardLease(path string, createDir bool) (*os.File, error) {
	dir := filepath.Dir(path)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Ext(path) != ".json" {
		return nil, errGuardJournal
	}
	if createDir {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errGuardJournal
		}
	}
	var stat unix.Stat_t
	if unix.Lstat(dir, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR ||
		stat.Mode&0o777 != 0o700 || int(stat.Uid) != os.Geteuid() {
		return nil, errGuardJournal
	}
	// An account that can change a folder above could move the journal's folder and put another in
	// its place (issue 1734).
	if state.CheckParents(filepath.Dir(dir)) != nil {
		return nil, errGuardJournal
	}
	return openGuardPrivateFile(path+".lease", unix.O_RDWR|unix.O_CREAT)
}

// lockGuardLease takes the exclusive lock of a lease that no live guard is meant to hold.
// A lock belongs to the open file, not to the process. A process that any goroutine forks
// keeps a copy of every open file until it runs its program, so a lease that was locked and
// closed a moment earlier can still be locked by that copy. Such a copy lets go within
// moments, and the lock is tried again until ctx ends. A holder that stays keeps the lease.
// The context is checked before each try and after the lock is taken, so a lock is never
// kept after ctx ended. A context that ends returns its own error, so a caller can tell a
// time-out from a journal problem.
func lockGuardLease(ctx context.Context, lease *os.File) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			if err := ctx.Err(); err != nil {
				_ = unix.Flock(int(lease.Fd()), unix.LOCK_UN)
				return err
			}
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return errGuardJournal
		}
		retry := time.NewTimer(guardLeaseRetry)
		select {
		case <-ctx.Done():
			retry.Stop()
			return ctx.Err()
		case <-retry.C:
		}
	}
}

func openGuardPrivateFile(path string, flags int) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	if guardFileOpened != nil {
		guardFileOpened(path)
	}
	// One observation of the file decides both answers. A second one could
	// meet a rename that the first one did not.
	var stat unix.Stat_t
	err = unix.Fstat(fd, &stat)
	if err != nil || !guardPrivateFileStat(stat) {
		_ = unix.Close(fd)
		if err == nil && stat.Nlink == 0 {
			return nil, errGuardFileReplaced
		}
		return nil, errGuardJournal
	}
	return os.NewFile(uintptr(fd), path), nil
}

// guardFileOpened runs between the open of a private file and its check. Only tests set it, to
// replace the file at that moment.
var guardFileOpened func(path string)

func isGuardPrivateFile(fd int) bool {
	var stat unix.Stat_t
	return unix.Fstat(fd, &stat) == nil && guardPrivateFileStat(stat)
}

func guardPrivateFileStat(stat unix.Stat_t) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFREG && stat.Mode&0o777 == 0o600 && stat.Nlink == 1 &&
		int(stat.Uid) == os.Geteuid()
}

func validGuardLease(path string, lease *os.File) bool {
	other, err := openGuardPrivateFile(path+".lease", unix.O_RDWR)
	if err != nil {
		return false
	}
	defer other.Close()
	held, err := lease.Stat()
	named, namedErr := other.Stat()
	if err != nil || namedErr != nil || !os.SameFile(held, named) {
		return false
	}
	err = unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	return errors.Is(err, unix.EWOULDBLOCK) && unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
}

// guardJournalReplacedWait bounds how long a read opens the journal's name again while newer
// records replace the file that it opened. A writer publishes each record with one rename, so the
// replacements end within moments; only a writer that never stops replacing the record reaches it.
const guardJournalReplacedWait = 2 * time.Second

func readGuardJournal(path string) (guardJournal, error) {
	var record guardJournal
	// Each record is published by a rename. A rename between the open and the
	// check of the opened file leaves that file without a link, and the check
	// refuses it. The name then holds the newer record, so the read opens the
	// name again. The leader meets this when it reads the journal while the
	// supervisor writes the guarded record, often on macOS. On a loaded host
	// many reads in a row can meet a rename (issue 1903), so the read pauses
	// between its tries and stops only at a bound of time, not of tries.
	file, err := openGuardPrivateFile(path, unix.O_RDONLY)
	for deadline := time.Now().Add(guardJournalReplacedWait); errors.Is(err, errGuardFileReplaced) && time.Now().Before(deadline); {
		time.Sleep(guardLeaseRetry)
		file, err = openGuardPrivateFile(path, unix.O_RDONLY)
	}
	if err != nil {
		return record, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, guardJournalLimit+1))
	if err != nil || len(data) > guardJournalLimit || json.Unmarshal(data, &record) != nil {
		return record, errGuardJournal
	}
	return record, nil
}

func writeGuardJournal(path string, record guardJournal) error {
	data, err := json.Marshal(record)
	if err != nil || len(data) > guardJournalLimit ||
		state.WriteAtomic(filepath.Dir(path), filepath.Base(path), data) != nil {
		return errGuardJournal
	}
	return nil
}

func prepareGuardJournal(path string, dir *os.File) error {
	record, err := readGuardJournal(path)
	if errors.Is(err, os.ErrNotExist) {
		// Descriptions can run with an ephemeral record and no agent identifiers.
		var stat unix.Stat_t
		if dir == nil || unix.Fstat(int(dir.Fd()), &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
			return errGuardJournal
		}
		record = guardJournal{
			Phase: guardPendingLaunch, CheckoutPath: dir.Name(), Device: uint64(stat.Dev), Inode: stat.Ino,
		}
		return writeGuardJournal(path, record)
	}
	if err != nil || !record.pendingWithoutLaunch() || !record.matchesDirectory(dir) {
		return errGuardJournal
	}
	return nil
}

// Recovery reads proof under the lease and never takes over signaling authority.
func recoverGuard(ctx context.Context, path string, probe func(int) (guardIdentity, error)) error {
	probeSupervisor := probe
	if probeSupervisor == nil {
		probeSupervisor = nativeGuardIdentity
	}
	lease, err := openGuardLease(path, false)
	if err != nil {
		return errGuardJournal
	}
	defer lease.Close()
	ticker := time.NewTicker(guardPollInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		err = unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return recoverGuardUnderLease(ctx, path, lease, probe)
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return errGuardJournal
		}
		// A record may be visible before its directory sync completes. Wait for
		// the lease even if the record already contains proof.
		if record, err := readGuardJournal(path); err == nil && record.hasProcessIdentity() {
			supervisor, err := probeSupervisor(record.SupervisorPID)
			if err != nil || supervisor.StartTime != record.SupervisorStartTime || supervisor.BootIdentity != record.BootIdentity {
				// The supervisor may have exited between observing the lock and
				// probing its identity. Retry once under the lease.
				if unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil {
					return recoverGuardUnderLease(ctx, path, lease, probe)
				}
				// The supervisor is gone, and the guard that shares its lease still holds it.
				if !record.GroupGone {
					return earlierAgentRunning(record)
				}
				return errGuardUnproved
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

func recoverGuardUnderLease(ctx context.Context, path string, lease *os.File, probe func(int) (guardIdentity, error)) error {
	record, err := readGuardJournal(path)
	if err != nil {
		return errGuardJournal
	}
	if record.pendingWithoutLaunch() {
		return nil
	}
	if record.kept() {
		return recoverKeptUnderLease(ctx, path, lease, record)
	}
	hasIdentity := record.hasProcessIdentity()
	switch record.Phase {
	case guardGuarded, guardCleanupPending, guardRefused:
		if record.GroupGone && (hasIdentity || (record.Phase != guardGuarded && record.noProcessIdentity())) {
			if state.SyncDir(filepath.Dir(path)) != nil {
				return errGuardJournal
			}
			return nil
		}
		// Only native recovery can compare the record with the host's boot.
		if hasIdentity && probe == nil {
			boot, err := nativeGuardBoot()
			if err != nil {
				return errGuardJournal
			}
			if boot != record.BootIdentity {
				if !validGuardLease(path, lease) {
					return errGuardJournal
				}
				record.GroupGone = true
				return writeGuardJournal(path, record)
			}
		}
	}
	if hasIdentity {
		if probe == nil {
			probe = nativeGuardIdentity
		}
		identity, err := probe(record.GuardPID)
		if err == nil && identity == (guardIdentity{record.GuardStartTime, record.BootIdentity, record.GroupID}) {
			// The supervisor is gone and the guard's leader still runs.
			return earlierAgentRunning(record)
		}
		// The guard's leader is gone, or a new process took its number. When no process of the
		// machine belongs to the recorded group any more, the group is gone, and this client writes
		// the proof that the supervisor could not write. A group whose number a new process took
		// still has members, so it is never taken as gone. Nothing is signalled.
		empty, err := guardGroupEmpty(guardCensus, record.GroupID)
		switch {
		case err != nil:
			return errGuardJournal
		case !empty:
			return earlierAgentRunning(record)
		case !validGuardLease(path, lease):
			return errGuardJournal
		}
		record.GroupGone = true
		return writeGuardJournal(path, record)
	}
	return errGuardUnproved
}

// The supervisor uses this barrier only in tests.
var beforeGuardTermination func(context.Context) error
