package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
	"golang.org/x/sys/unix"
)

const guardFixtureLimit = 8 * time.Second

// Decode the record independently of the writer and the recovery reader.
type guardFixtureRecord struct {
	AgentID             string `json:"agent_id"`
	StartID             string `json:"start_id"`
	RunID               string `json:"run_id"`
	Phase               string `json:"phase"`
	SupervisorPID       int    `json:"supervisor_pid"`
	SupervisorStartTime uint64 `json:"supervisor_start_time"`
	GuardPID            int    `json:"guard_pid"`
	GroupID             int    `json:"group_id"`
	GuardStartTime      uint64 `json:"guard_start_time"`
	BootIdentity        string `json:"boot_identity"`
	CheckoutPath        string `json:"checkout_path"`
	Device              uint64 `json:"device"`
	Inode               uint64 `json:"inode"`
	Unborn              bool   `json:"unborn"`
	GroupGone           bool   `json:"group_gone,omitempty"`
}

func TestSprint5GuardJournal(t *testing.T) {
	// Serial. This case installs a process-wide state hook.
	t.Run("sync before spawn", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		fixture.mark(t, "hold-sync")
		fixture.startRunner(t)
		fixture.await(t, "before-sync", "the supervisor did not reach the guarded journal sync")
		record := fixture.guardedRecord(t)
		if fixture.has("adapter-entered") || fixture.has("runner-ack") {
			t.Error("the adapter or runner received acknowledgement before the guarded record synced")
		}
		info, err := os.Stat(fixture.journal())
		dir, dirErr := os.Stat(filepath.Dir(fixture.journal()))
		if err != nil || dirErr != nil || info.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
			t.Error("the journal record and runner directory must be private")
		}
		fixture.mark(t, "allow-sync")
		fixture.awaitStartup(t)
		var entry guardFixtureAdapterEntry
		if !fixture.read("adapter-entered", &entry) || !entry.RecordSynced || entry.GuardPID != record.GuardPID {
			t.Fatal("the adapter entered before the guarded journal record synced")
		}
		fixture.mark(t, "stop")
		fixture.awaitGroupProof(t)
	})

	t.Run("sync stays ahead of acknowledgement and adapter entry", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		fixture.mark(t, "hold-sync")
		fixture.startRunner(t)
		fixture.await(t, "before-sync", "the supervisor did not reach the guarded journal sync")

		// Give a concurrent spawn time to reach both witnesses while the sync is held.
		time.Sleep(300 * time.Millisecond)
		if fixture.has("runner-ack") {
			t.Error("the runner received acknowledgement while the guarded record sync was held")
		}
		if fixture.has("adapter-entered") {
			t.Error("the adapter entered while the guarded record sync was held")
		}
		fixture.mark(t, "allow-sync")
		fixture.awaitStartup(t)
		fixture.mark(t, "stop")
		fixture.awaitGroupProof(t)
	})

	for _, test := range []struct {
		name  string
		phase string
		proof bool
		probe func(int) (guardIdentity, error)
		gone  bool
	}{
		{name: "pending without a launch", phase: "pending_launch", gone: true},
		{name: "exited with durable proof", phase: "guarded", proof: true, gone: true},
		{name: "live matching identity", phase: "guarded", probe: func(pid int) (guardIdentity, error) {
			return guardIdentity{StartTime: uint64(pid + 100), BootIdentity: "fixture-boot", GroupID: pid}, nil
		}},
		{name: "reused process identity", phase: "guarded", probe: func(pid int) (guardIdentity, error) {
			return guardIdentity{StartTime: uint64(pid + 101), BootIdentity: "fixture-boot", GroupID: pid}, nil
		}},
		{name: "missing authority without exit proof", phase: "guarded", probe: func(int) (guardIdentity, error) {
			return guardIdentity{}, unix.ESRCH
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fixture := newGuardFixture(t)
			record := fixture.record(t, test.phase)
			if test.phase == "guarded" {
				record.SupervisorPID, record.GuardPID = fixture.reusedIDs(t)
				record.GroupID = record.GuardPID
				record.SupervisorStartTime = uint64(record.SupervisorPID + 100)
				record.GuardStartTime = uint64(record.GuardPID + 100)
				record.BootIdentity, record.GroupGone = "fixture-boot", test.proof
			}
			fixture.writeRecord(t, record)
			var probed bool
			probe := func(pid int) (guardIdentity, error) {
				probed = true
				if test.probe == nil {
					return guardIdentity{}, unix.ESRCH
				}
				return test.probe(pid)
			}
			ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
			defer cancel()
			err := recoverGuard(ctx, fixture.journal(), probe)
			if (err == nil) != test.gone {
				t.Error("journal recovery gave the wrong decision about proven group absence")
			}
			if !test.gone && !probed {
				t.Error("journal recovery did not check the injected native identity")
			}
			if !test.gone {
				after := fixture.readRecord(t)
				if after.GroupGone || after.Phase == "cleanup_pending" {
					t.Error("unverified recovery persisted release eligibility")
				}
			}
		})
	}

	t.Run("durable exact start refusal", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		record := fixture.record(t, "refused")
		record.GroupGone = true
		fixture.writeRecord(t, record)
		for range 2 {
			fixture.requireRefused(t)
		}
		if fixture.has("adapter-entered") || fixture.readRecord(t) != record {
			t.Fatal("reusing the exact refused start must preserve its record and leave the adapter unstarted")
		}
	})

	t.Run("recovery syncs the directory before accepting proof", func(t *testing.T) {
		// Serial. This case installs a process-wide state hook.
		fixture := newGuardFixture(t)
		record := fixture.record(t, "cleanup_pending")
		record.GroupGone = true
		fixture.writeRecord(t, record)
		ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
		defer cancel()

		var attempted bool
		err := func() error {
			restore := state.SetSyncFolderForTest(func(path string) error {
				if path == fixture.path("runner") {
					attempted = true
					return errors.New("fixture withheld the exit proof directory sync")
				}
				return syncGuardFixtureDirectory(path)
			})
			defer restore()
			return recoverGuard(ctx, fixture.journal(), nil)
		}()
		if !attempted || err == nil {
			t.Error("recovery accepted proof without a successful journal directory sync")
		}
		if err := recoverGuard(ctx, fixture.journal(), nil); err != nil {
			t.Fatal("recovery did not accept the same proof after the directory sync succeeded")
		}
	})
}

// TestSprint5GuardNative starts private guard, runner and adapter processes from this binary.
// Only the identity reuse case runs before the other subtests resume in parallel.
func TestSprint5GuardNative(t *testing.T) {
	// Serial. The identity reuse case must reacquire its lease without concurrent forks in this package.
	for _, action := range []string{"adapter exits", "explicit stop", "runner dies before acknowledgement", "runner dies after acknowledgement", "guard dies before runner"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			fixture := newGuardFixture(t)
			if action == "runner dies before acknowledgement" {
				fixture.mark(t, "hold-sync")
			}
			if action == "adapter exits" || action == "guard dies before runner" {
				fixture.mark(t, "hold-termination")
			}
			if action == "guard dies before runner" || action == "explicit stop" {
				fixture.mark(t, "hold-proof-sync")
			}
			client := fixture.startRunner(t)
			if action == "runner dies before acknowledgement" {
				fixture.await(t, "before-sync", "the supervisor did not reach the pre-acknowledgement barrier")
				record := fixture.guardedRecord(t)
				fixture.crash(t, client)
				fixture.mark(t, "allow-sync")
				fixture.requireRecovery(t, record.GuardPID)
				if fixture.has("adapter-entered") {
					t.Fatal("the adapter started after the runner died before acknowledgement")
				}
				return
			}

			fixture.awaitStartup(t)
			record := fixture.guardedRecord(t)
			adapter, child := fixture.requireGroup(t, record, client)
			switch action {
			case "adapter exits":
				fixture.mark(t, "exit-adapter")
				fixture.await(t, "before-termination", "the supervisor did not observe adapter exit")
				if fixture.live(adapter) || !fixture.live(child) {
					t.Fatal("the adapter must have exited and its child must still be alive")
				}
				fixture.mark(t, "probe-group")
				fixture.await(t, "probe-finished", "GroupGone did not return when its context ended")
				if fixture.has("probe-claimed-absence") {
					t.Error("adapter wait alone claimed group absence while its child was still alive")
				}
				if fixture.readRecord(t).GroupGone {
					t.Error("adapter wait alone persisted group absence while its child was still alive")
				}
				fixture.mark(t, "allow-termination")
				fixture.awaitGroupProof(t)
			case "explicit stop":
				fixture.mark(t, "stop")
				ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
				defer cancel()
				if !guardFixtureWait(ctx, func() bool { return !fixture.live(child) }) {
					t.Fatal("explicit stop left the adapter's child alive")
				}
				fixture.await(t, "before-proof-sync", "explicit stop did not reach the group proof sync")
				if fixture.has("group-proven") {
					t.Error("explicit stop reported group absence before the exit record synced")
				}
				fixture.mark(t, "allow-proof-sync")
				fixture.awaitGroupProof(t)
			case "runner dies after acknowledgement":
				fixture.crash(t, client)
				fixture.requireRecovery(t, adapter, child, record.GuardPID)
			case "guard dies before runner":
				fixture.crash(t, record.GuardPID)
				fixture.await(t, "before-termination", "the independent supervisor did not observe the guard's exit")
				if !fixture.live(adapter) || !fixture.live(child) || !fixture.live(record.SupervisorPID) {
					t.Fatal("the guard must die first while the independent supervisor and both adapter processes are live")
				}
				fixture.crash(t, client)
				fixture.mark(t, "allow-termination")
				fixture.await(t, "before-proof-sync", "the supervisor did not reach the durable group proof boundary")
				fixture.requireGone(t, adapter, child, record.GuardPID)
				if runtime.GOOS == "linux" {
					fixture.requireUnreapedLinuxLeader(t, record)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				if recoverGuard(ctx, fixture.journal(), nil) == nil {
					t.Error("a replacement accepted an exit record before the supervisor synced it")
				}
				cancel()
				fixture.mark(t, "allow-proof-sync")
				fixture.requireRecovery(t, adapter, child, record.GuardPID)
			}
			fixture.requireGone(t, adapter, child, record.GuardPID)
		})
	}

	t.Run("unrelated group at a reused identity", func(t *testing.T) {
		// Serial. The other guards must not inherit the lease between the two recovery attempts.
		fixture := newGuardFixture(t)
		supervisor, pid := fixture.reusedIDs(t)
		supervisorIdentity, supervisorErr := nativeGuardIdentity(supervisor)
		guardIdentity, guardErr := nativeGuardIdentity(pid)
		if supervisorErr != nil || guardErr != nil || supervisorIdentity.BootIdentity != guardIdentity.BootIdentity {
			t.Fatal("read the current boot and reused process identities")
		}
		record := fixture.record(t, "guarded")
		record.SupervisorPID, record.GuardPID, record.GroupID = supervisor, pid, pid
		record.SupervisorStartTime = supervisorIdentity.StartTime + 1
		record.GuardStartTime = guardIdentity.StartTime + 1

		t.Run("different boot persists proof", func(t *testing.T) {
			// Serial. Both checks change the same guard record.
			// The ruling of 2026-11-28 says, "a record whose boot identity differs from the current boot proves that the old group is gone.
			// Recovery then saves the proof as it does for a confirmed exit and succeeds, and it signals nothing."
			record.BootIdentity = "different-" + guardIdentity.BootIdentity
			fixture.writeRecord(t, record)
			ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
			defer cancel()
			if err := recoverGuard(ctx, fixture.journal(), nil); err != nil {
				t.Error("recovery did not accept a different boot as proof that the old group was gone")
			}
			proof := record
			proof.GroupGone = true
			if fixture.readRecord(t) != proof {
				t.Error("recovery did not save the group exit proof for the previous boot")
			}
		})

		t.Run("same boot with changed start fails closed", func(t *testing.T) {
			// Serial. Both checks change the same guard record.
			record.BootIdentity = guardIdentity.BootIdentity
			fixture.writeRecord(t, record)
			ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
			defer cancel()
			if err := recoverGuard(ctx, fixture.journal(), nil); err == nil || fixture.readRecord(t) != record {
				t.Error("recovery accepted or rewrote an unproved group on the current boot")
			}

			record.GroupGone = true
			fixture.writeRecord(t, record)
			if err := recoverGuard(ctx, fixture.journal(), nil); err != nil {
				t.Error("durable proof of the original group's exit did not survive identity reuse")
			}
		})

		fixture.mark(t, "check-unrelated")
		fixture.await(t, "unrelated-responsive", "the unrelated group did not survive recovery")
		if fixture.has("unrelated-signalled") || !fixture.live(pid) || !fixture.live(supervisor) {
			t.Fatal("recovery signalled the unrelated group")
		}
	})

	t.Run("supervisor survives a shutdown signal", func(t *testing.T) {
		t.Parallel()
		for _, test := range []struct {
			name   string
			signal unix.Signal
		}{
			{"interrupt", unix.SIGINT},
			{"hangup", unix.SIGHUP},
			{"termination", unix.SIGTERM},
			// Issue 1747. A terminal sends the quit signal on Control-backslash.
			{"quit", unix.SIGQUIT},
		} {
			t.Run(test.name, func(t *testing.T) {
				t.Parallel()
				fixture := newGuardFixture(t)
				fixture.mark(t, "hold-termination")
				client := fixture.startRunner(t)
				fixture.awaitStartup(t)
				record := fixture.guardedRecord(t)
				adapter, child := fixture.requireGroup(t, record, client)
				supervisor, err := nativeGuardProcess(record.SupervisorPID)
				if err != nil || record.SupervisorPID <= 1 || supervisor.parent != client ||
					supervisor.start != record.SupervisorStartTime || supervisor.group == record.GroupID ||
					supervisor.exited || !fixture.live(record.SupervisorPID) {
					t.Fatal("refuse to signal a process without the verified fixture supervisor identity")
				}
				if err := unix.Kill(record.SupervisorPID, test.signal); err != nil {
					t.Fatal("send the shutdown signal to the fixture supervisor")
				}
				fixture.mark(t, "probe-group")
				fixture.await(t, "probe-finished", "the runner did not check for premature group exit")
				if !fixture.live(record.SupervisorPID) || fixture.has("before-termination") ||
					fixture.has("probe-claimed-absence") || fixture.readRecord(t).GroupGone {
					t.Fatal("the supervisor did not survive the shutdown signal with the group still guarded")
				}
				fixture.requireGroup(t, record, client)
				fixture.crash(t, client)
				fixture.await(t, "before-termination", "the surviving supervisor did not observe runner death")
				fixture.mark(t, "allow-termination")
				fixture.requireRecovery(t, adapter, child, record.GuardPID)
			})
		}
	})

	t.Run("final wait checks for live group members", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		fixture.mark(t, "observe-final-census")
		client := fixture.startRunner(t)
		fixture.awaitStartup(t)
		record := fixture.guardedRecord(t)
		adapter, child := fixture.requireGroup(t, record, client)

		fixture.mark(t, "stop")
		fixture.awaitGroupProof(t)
		if !fixture.has("final-census-rechecked") {
			t.Error("the final wait accepted leader exit without retrying a census that found a live member")
		}
		fixture.requireGone(t, adapter, child, record.GuardPID, record.SupervisorPID)
	})

	t.Run("signal rejects a mismatched boot", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		_, pid := fixture.reusedIDs(t)
		group, _, err := ownGuardGroup(pid)
		// Signal zero checks acceptance without delivering a signal to the group.
		if err != nil || group.signal(0) != nil {
			t.Fatal("the verified fixture group did not pass the signal checks")
		}
		group.identity.BootIdentity = "different-" + group.identity.BootIdentity
		if err := group.signal(0); err == nil {
			t.Error("a different boot identity reached the group signal")
		}
	})

	t.Run("signal requires a direct child", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		pid := fixture.start(t, "guard-fixture-unrelated")
		fixture.await(t, "unrelated-ready", "the unrelated group did not register")
		if !fixture.write("signal-parent-target", pid) {
			t.Fatal("publish the fixture group for the sibling signal check")
		}
		fixture.start(t, "guard-fixture-supervisor-witness")
		var accepted bool
		fixture.await(t, "signal-parent-result", "the sibling did not check its authority over the fixture group")
		if !fixture.read("signal-parent-result", &accepted) || accepted {
			t.Error("a verified fixture group without direct parentage reached the group signal")
		}
	})

	t.Run("proof requires the current lease", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		fixture.mark(t, "hold-termination")
		client := fixture.startRunner(t)
		fixture.awaitStartup(t)
		record := fixture.guardedRecord(t)
		adapter, child := fixture.requireGroup(t, record, client)
		fixture.crash(t, client)
		fixture.await(t, "before-termination", "the supervisor did not reach the teardown barrier")

		path := fixture.journal() + ".lease"
		if err := os.Rename(path, path+".superseded"); err != nil {
			t.Fatal("move the supervisor's held lease aside")
		}
		lease, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal("create the replacement lease")
		}
		defer lease.Close()
		if err := unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatal("hold the replacement lease")
		}
		fixture.mark(t, "allow-termination")
		ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
		defer cancel()
		if !guardFixtureWait(ctx, fixture.noLiveMembers) {
			t.Fatal("the supervisor did not finish tearing down the group after its lease changed")
		}
		fixture.requireGone(t, adapter, child, record.GuardPID, record.SupervisorPID)
		if fixture.readRecord(t) != record {
			t.Error("the supervisor changed the journal after losing the current lease")
		}
	})

	t.Run("adapter replacement after hashing is refused", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		guardFixtureCopyExecutable(t, fixture.path("replacement-adapter"))
		fixture.mark(t, "hold-adapter-start")
		fixture.startRunner(t)
		fixture.await(t, "before-adapter-start", "the leader did not finish hashing the launch members")

		if err := os.Rename(fixture.path("replacement-adapter"), fixture.path("adapter")); err != nil {
			t.Fatal("replace the hashed adapter with a different inode")
		}
		fixture.mark(t, "allow-adapter-start")
		ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
		defer cancel()
		if !guardFixtureWait(ctx, func() bool {
			return fixture.has("runner-rejected") || fixture.has("runner-ack") || fixture.has("adapter-entered") || fixture.has("fixture-failed")
		}) {
			t.Fatal("the guard did not decide whether to start the replacement adapter")
		}
		if !fixture.has("runner-rejected") || fixture.has("runner-ack") || fixture.has("adapter-entered") {
			t.Error("the guard did not refuse the adapter that replaced the hashed file")
			if fixture.has("runner-ack") || fixture.has("adapter-entered") {
				fixture.awaitStartup(t)
				fixture.mark(t, "stop")
				fixture.awaitGroupProof(t)
			}
		}
	})

	t.Run("guard role rejects missing inherited handoff", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		pid := fixture.start(t, "agent-guard")
		select {
		case err := <-fixture.waited[pid]:
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() <= 0 || exit.ExitCode() == 91 || fixture.has("adapter-entered") {
				t.Fatal("the private guard role must refuse a missing inherited handoff")
			}
		case <-time.After(guardFixtureLimit):
			t.Fatal("the private guard role did not reject the missing handoff")
		}
	})

	for _, target := range []string{"adapter", "companion", "override"} {
		t.Run("changed "+target, func(t *testing.T) {
			t.Parallel()
			fixture := newGuardFixture(t)
			fixture.writeRecord(t, fixture.record(t, "pending_launch"))
			fixture.mark(t, "change-"+target)
			fixture.requireRefused(t)
			if fixture.has("adapter-entered") {
				t.Fatal("a changed launch member reached adapter entry")
			}
		})
	}

	t.Run("relative search path is excluded", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		fixture.mark(t, "relative-path")
		fixture.startRunner(t)
		ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
		defer cancel()
		if !guardFixtureWait(ctx, func() bool {
			return fixture.has("runner-rejected") || fixture.has("adapter-ready") || fixture.has("fixture-failed")
		}) {
			t.Fatal("the guard did not handle a relative search path")
		}
		if fixture.has("runner-rejected") {
			if fixture.has("adapter-entered") {
				t.Fatal("the adapter was started despite rejection of its search path")
			}
			return
		}
		var entry guardFixtureAdapterEntry
		if !fixture.read("adapter-entered", &entry) || !entry.SearchPathOK {
			t.Fatal("the guard did not exclude the relative search entry from adapter launch")
		}
		fixture.mark(t, "stop")
		fixture.awaitGroupProof(t)
	})

	t.Run("held directory and adapter environment", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		fixture.mark(t, "check-launch")
		fixture.startRunner(t)
		fixture.awaitStartup(t)
		var entry guardFixtureAdapterEntry
		if !fixture.read("adapter-entered", &entry) || !entry.DirectoryOK || !entry.EnvironmentOK {
			t.Error("the adapter did not use the held directory and exact allowed environment")
		}
		fixture.await(t, "streams-checked", "the private handoff did not connect adapter input and output")
		fixture.mark(t, "stop")
		fixture.awaitGroupProof(t)
		logged, err := os.ReadFile(fixture.path("service-stderr"))
		if err != nil || fixture.has("unexpected-output") || bytes.Contains(logged, []byte("fixture standard error")) {
			t.Fatal("the adapter's standard error escaped into the output stream or runner logs")
		}
	})

	// Issue 1748. The supervisor catches its shutdown signals, and a caught signal returns to its
	// default when the leader starts. A supervisor that ignored them instead would pass them on
	// ignored, and the adapter would never end on an interrupt or a hangup.
	t.Run("adapter starts with the default shutdown signals", func(t *testing.T) {
		t.Parallel()
		fixture := newGuardFixture(t)
		fixture.startRunner(t)
		fixture.awaitStartup(t)
		var entry guardFixtureAdapterEntry
		if !fixture.read("adapter-entered", &entry) {
			t.Fatal("read the adapter's entry")
		}
		if len(entry.IgnoredSignals) != 0 {
			t.Errorf("the adapter started with these shutdown signals ignored: %v", entry.IgnoredSignals)
		}
		fixture.mark(t, "stop")
		fixture.awaitGroupProof(t)
	})
}

type guardFixture struct {
	root   string
	waited map[int]<-chan error
}

type guardFixtureMember struct {
	Role  string `json:"role"`
	PID   int    `json:"pid"`
	PPID  int    `json:"ppid"`
	Group int    `json:"group"`
}

type guardFixtureAdapterEntry struct {
	PID           int  `json:"pid"`
	GuardPID      int  `json:"guard_pid"`
	RecordSynced  bool `json:"record_synced"`
	DirectoryOK   bool `json:"directory_ok"`
	EnvironmentOK bool `json:"environment_ok"`
	SearchPathOK  bool `json:"search_path_ok"`
	// IgnoredSignals lists the shutdown signals that the adapter started with ignored.
	IgnoredSignals []string `json:"ignored_signals"`
}

func newGuardFixture(t *testing.T) guardFixture {
	t.Helper()
	fixture := guardFixture{root: claimTestRoot(t), waited: make(map[int]<-chan error)}
	for _, name := range []string{"runner", "checkout", "members"} {
		if err := os.Mkdir(fixture.path(name), 0o700); err != nil {
			t.Fatal("create a private guard fixture directory")
		}
	}
	owner, err := os.OpenFile(fixture.path("owner"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal("create the guard fixture lifetime lock")
	}
	t.Cleanup(func() {
		_ = owner.Close()
		ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
		defer cancel()
		for _, done := range fixture.waited {
			select {
			case <-done:
			case <-ctx.Done():
				t.Error("a direct guard fixture process did not exit at cleanup")
			}
		}
		if !guardFixtureWait(ctx, fixture.noLiveMembers) {
			t.Error("a descendant guard fixture process did not exit at cleanup")
		}
	})
	if err := unix.Flock(int(owner.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal("hold the guard fixture lifetime lock")
	}
	for _, name := range []string{"helper", "adapter", "companion", "override"} {
		guardFixtureCopyExecutable(t, fixture.path(name))
	}
	return fixture
}

func guardFixtureCopyExecutable(t *testing.T, path string) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal("find the fixture test binary")
	}
	in, err := os.Open(program)
	if err != nil {
		t.Fatal("open the fixture test binary")
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o500)
	if err != nil {
		t.Fatal("create a private copy of the fixture test binary")
	}
	_, copyErr := io.Copy(out, in)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		t.Fatal("copy the fixture test binary")
	}
}

func (f guardFixture) path(name string) string { return filepath.Join(f.root, name) }
func (f guardFixture) journal() string         { return f.path("runner/start.json") }

func (f guardFixture) record(t *testing.T, phase string) guardFixtureRecord {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Stat(f.path("checkout"), &stat); err != nil {
		t.Fatal("stat the fixture checkout")
	}
	return guardFixtureRecord{
		AgentID: "fixture-agent", StartID: "start", RunID: "fixture-run", Phase: phase,
		CheckoutPath: f.path("checkout"), Device: uint64(stat.Dev), Inode: stat.Ino, Unborn: true,
	}
}

func (f guardFixture) writeRecord(t *testing.T, record guardFixtureRecord) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil || state.WriteAtomic(f.path("runner"), "start.json", data) != nil {
		t.Fatal("write the guard fixture record")
	}
}

func (f guardFixture) readRecord(t *testing.T) guardFixtureRecord {
	t.Helper()
	var record guardFixtureRecord
	if !f.read("runner/start.json", &record) {
		t.Fatal("read the saved guard fixture record")
	}
	return record
}

func (f guardFixture) guardedRecord(t *testing.T) guardFixtureRecord {
	t.Helper()
	record := f.readRecord(t)
	pending := f.record(t, "pending_launch")
	if record.Phase != "guarded" || record.GroupGone || record.AgentID != pending.AgentID || record.StartID != pending.StartID || record.RunID != pending.RunID ||
		record.CheckoutPath != pending.CheckoutPath || record.Device != pending.Device || record.Inode != pending.Inode || !record.Unborn ||
		record.SupervisorPID <= 1 || record.GuardPID <= 1 || record.GuardPID != record.GroupID || record.SupervisorPID == record.GuardPID ||
		record.SupervisorStartTime == 0 || record.GuardStartTime == 0 || record.BootIdentity == "" {
		t.Fatal("the journal did not preserve the exact start, checkout and native process identities")
	}
	return record
}

func (f guardFixture) write(name string, value any) bool {
	data, err := json.Marshal(value)
	if err != nil {
		return false
	}
	path := f.path(name)
	return os.WriteFile(path+".next", data, 0o600) == nil && os.Rename(path+".next", path) == nil
}

func (f guardFixture) mark(t *testing.T, name string) {
	t.Helper()
	if !f.write(name, true) {
		t.Fatal("write a guard fixture marker")
	}
}

func (f guardFixture) read(name string, value any) bool {
	data, err := os.ReadFile(f.path(name))
	return err == nil && json.Unmarshal(data, value) == nil
}

func (f guardFixture) has(name string) bool {
	_, err := os.Stat(f.path(name))
	return err == nil
}

func guardFixtureWait(ctx context.Context, condition func() bool) bool {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for !condition() {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
	return true
}

func (f guardFixture) await(t *testing.T, name, failure string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
	defer cancel()
	if !guardFixtureWait(ctx, func() bool { return f.has(name) || f.has("fixture-failed") }) || !f.has(name) {
		t.Fatal(failure)
	}
}

func (f guardFixture) start(t *testing.T, mode string) int {
	t.Helper()
	cmd := exec.Command(f.path("helper"), mode)
	cmd.Env = []string{"GORACE=atexit_sleep_ms=0"}
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	if mode == "guard-fixture-runner" && f.has("check-launch") {
		stderr, err := os.OpenFile(f.path("service-stderr"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			t.Fatal("capture the guard fixture runner's standard error")
		}
		defer stderr.Close()
		cmd.Stderr = stderr
	}
	if err := cmd.Start(); err != nil {
		t.Fatal("start the private copy of the guard test binary")
	}
	done := make(chan error, 1)
	f.waited[cmd.Process.Pid] = done
	go func() {
		done <- cmd.Wait()
		close(done)
	}()
	return cmd.Process.Pid
}

func (f guardFixture) startRunner(t *testing.T) int {
	t.Helper()
	f.writeRecord(t, f.record(t, "pending_launch"))
	return f.start(t, "guard-fixture-runner")
}

func (f guardFixture) requireRefused(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
	defer cancel()
	spec, ok := f.spec()
	if !ok {
		t.Fatal("prepare a guard launch refusal fixture")
	}
	defer spec.Directory.Close()
	process, err := startGuard(ctx, spec)
	if process != nil && process.Input != nil {
		t.Cleanup(func() { _ = process.Input.Close() })
	}
	if err == nil || process != nil {
		t.Fatal("the guard accepted a refused start or invalid launch member")
	}
}

func (f guardFixture) awaitStartup(t *testing.T) {
	t.Helper()
	f.await(t, "runner-ack", "the runner did not receive guarded launch acknowledgement")
	f.await(t, "adapter-ready", "the guard did not launch the inert adapter and child")
}

func (f guardFixture) awaitGroupProof(t *testing.T) {
	t.Helper()
	f.await(t, "group-proven", "the runner did not receive group exit proof")
	if f.has("live-at-group-proof") || !f.readRecord(t).GroupGone {
		t.Fatal("the runner received group exit proof before all members were gone and proof was saved")
	}
}

func (f guardFixture) requireRecovery(t *testing.T, pids ...int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
	defer cancel()
	if err := recoverGuard(ctx, f.journal(), nil); err != nil {
		t.Fatal("the replacement failed to recover the group after the runner died")
	}
	f.requireGone(t, pids...)
	if !f.readRecord(t).GroupGone {
		t.Fatal("the replacement accepted absence without a durable group exit proof")
	}
}

func (f guardFixture) member(pid int) (guardFixtureMember, bool) {
	var member guardFixtureMember
	ok := f.read(filepath.Join("members", strconv.Itoa(pid)+".json"), &member)
	return member, ok
}

func (f guardFixture) live(pid int) bool {
	return guardFixtureLockHeld(f.path(filepath.Join("members", strconv.Itoa(pid)+".lock")))
}

func (f guardFixture) requireGone(t *testing.T, pids ...int) {
	t.Helper()
	for _, pid := range pids {
		if f.live(pid) {
			t.Fatal("group absence was reported with a live fixture member")
		}
	}
}

func (f guardFixture) noLiveMembers() bool {
	files, err := os.ReadDir(f.path("members"))
	if err != nil {
		return false
	}
	for _, file := range files {
		if strings.HasSuffix(file.Name(), ".lock") && guardFixtureLockHeld(f.path(filepath.Join("members", file.Name()))) {
			return false
		}
	}
	return true
}

func guardFixtureLockHeld(path string) bool {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	return errors.Is(err, unix.EWOULDBLOCK)
}

func (f guardFixture) requireGroup(t *testing.T, record guardFixtureRecord, client int) (int, int) {
	t.Helper()
	var adapter, child int
	if !f.read("adapter-ready", &adapter) || !f.read("child-ready", &child) {
		t.Fatal("the adapter and child did not report their identities")
	}
	for pid, expected := range map[int]struct {
		role   string
		parent int
	}{
		record.SupervisorPID: {"agent-guard", client}, record.GuardPID: {"agent-guard", record.SupervisorPID},
		adapter: {"guard-fixture-adapter", record.GuardPID}, child: {"guard-fixture-child", adapter},
	} {
		member, ok := f.member(pid)
		group, err := unix.Getpgid(pid)
		if !ok || member.PID != pid || member.PPID != expected.parent || member.Role != expected.role ||
			err != nil || group != member.Group || !f.live(pid) || (group == record.GroupID) == (pid == record.SupervisorPID) {
			t.Fatal("the fixture did not observe the independent supervisor and its three managed processes")
		}
	}
	return adapter, child
}

// Reserve real, private process identities even when the recovery probe is synthetic.
func (f guardFixture) reusedIDs(t *testing.T) (int, int) {
	t.Helper()
	supervisor := f.start(t, "guard-fixture-supervisor-witness")
	guard := f.start(t, "guard-fixture-unrelated")
	f.await(t, "supervisor-witness-ready", "the supervisor witness did not register")
	f.await(t, "unrelated-ready", "the unrelated fixture did not register")
	for _, pid := range []int{supervisor, guard} {
		member, ok := f.member(pid)
		group, err := unix.Getpgid(pid)
		if !ok || member.PPID != os.Getpid() || group != pid || err != nil || !f.live(pid) {
			t.Fatal("an identity witness did not own its private process group")
		}
	}
	return supervisor, guard
}

func (f guardFixture) requireUnreapedLinuxLeader(t *testing.T, record guardFixtureRecord) {
	t.Helper()
	data, err := os.ReadFile("/proc/" + strconv.Itoa(record.GuardPID) + "/stat")
	if err != nil {
		t.Fatal("the supervisor reaped its group leader before the proof was durable")
	}
	_, fields, ok := strings.Cut(string(data), ") ")
	status := strings.Fields(fields)
	if !ok || len(status) < 3 || status[0] != "Z" || status[1] != strconv.Itoa(record.SupervisorPID) || status[2] != strconv.Itoa(record.GroupID) {
		t.Fatal("the unsynced proof must retain the original zombie leader under its supervisor")
	}
}

// The addressed process kills only itself, while holding its own registration lock.
func (f guardFixture) crash(t *testing.T, pid int) {
	t.Helper()
	member, ok := f.member(pid)
	group, err := unix.Getpgid(pid)
	if !ok || member.PID != pid || err != nil || member.Group != group || !f.live(pid) {
		t.Fatal("refuse to crash a process without a live fixture registration")
	}
	f.mark(t, "crash-"+strconv.Itoa(pid))
	ctx, cancel := context.WithTimeout(context.Background(), guardFixtureLimit)
	defer cancel()
	if !guardFixtureWait(ctx, func() bool { return !f.live(pid) }) {
		t.Fatal("the fixture process did not exit after its crash marker")
	}
	if done := f.waited[pid]; done != nil {
		select {
		case err := <-done:
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("the fixture runner did not exit with a crash signal")
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || status.Signal() != syscall.SIGKILL {
				t.Fatal("the fixture runner did not die from its crash signal")
			}
		case <-ctx.Done():
			t.Fatal("the fixture runner was not reaped after its crash")
		}
	}
}

// Keep the process witness locked until the operating system closes its descriptors.
var guardFixtureLifetime *os.File

// TestMain clears the group's and others' write bits from the creation mask. The guard journal
// refuses a folder above it that its group can write (issue 1734), as the state folder refuses
// such a parent, and a host whose mask is 002 would otherwise create every temporary folder of
// these tests writable by its group.
func TestMain(m *testing.M) {
	if len(os.Args) >= 4 && os.Args[1] == UsageRelayRole {
		os.Exit(UsageRelayMain(os.Args[2], os.Args[3:]))
	}
	unix.Umask(0o022)
	if len(os.Args) != 2 {
		os.Exit(runWithFixturePrograms(m))
	}
	mode := os.Args[1]
	switch mode {
	case "agent-guard", "guard-fixture-runner", "guard-fixture-adapter", "guard-fixture-child",
		"guard-fixture-unrelated", "guard-fixture-supervisor-witness":
	default:
		os.Exit(runWithFixturePrograms(m))
	}
	path, err := os.Executable()
	if err != nil {
		os.Exit(91)
	}
	fixture := guardFixture{root: filepath.Dir(path)}
	os.Exit(fixture.run(mode))
}

func (f guardFixture) run(mode string) int {
	pid := os.Getpid()
	name := filepath.Join("members", strconv.Itoa(pid))
	lock, err := os.OpenFile(f.path(name+".lock"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 91
	}
	guardFixtureLifetime = lock
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil || !guardFixtureLockHeld(f.path("owner")) {
		return 91
	}
	done := make(chan struct{})
	defer close(done)
	go f.watchLifetime(done, pid)
	group, err := unix.Getpgid(0)
	if err != nil || !f.write(name+".json", guardFixtureMember{Role: mode, PID: pid, PPID: os.Getppid(), Group: group}) {
		return 91
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*guardFixtureLimit)
	defer cancel()
	switch mode {
	case "agent-guard":
		return f.runGuard(ctx)
	case "guard-fixture-runner":
		return f.runRunner(ctx)
	case "guard-fixture-adapter":
		return f.runAdapter(ctx)
	case "guard-fixture-child":
		signal.Ignore(unix.SIGTERM)
		if !f.write("child-ready", pid) {
			return 91
		}
		<-ctx.Done()
	case "guard-fixture-unrelated":
		return f.runUnrelated(ctx)
	case "guard-fixture-supervisor-witness":
		if f.has("signal-parent-target") {
			return f.checkSignalParent()
		}
		if !f.write("supervisor-witness-ready", pid) {
			return 91
		}
		<-ctx.Done()
	}
	return 0
}

func (f guardFixture) checkSignalParent() int {
	var pid int
	if !f.read("signal-parent-target", &pid) || pid <= 1 || pid == os.Getpid() {
		return 91
	}
	member, ok := f.member(pid)
	process, processErr := nativeGuardProcess(pid)
	identity, identityErr := nativeGuardIdentity(pid)
	if !ok || member.PID != pid || member.Role != "guard-fixture-unrelated" ||
		member.PPID != os.Getppid() || member.Group != pid || !f.live(pid) ||
		processErr != nil || process.exited || process.parent != os.Getppid() ||
		identityErr != nil || identity.GroupID != pid || identity.StartTime != process.start {
		return 91
	}
	group := ownedGuardGroup{pid: pid, identity: identity}
	// The target is a verified sibling. Signal zero delivers nothing even if the parent check is absent.
	if !f.write("signal-parent-result", group.signal(0) == nil) {
		return 91
	}
	return 0
}

func (f guardFixture) watchLifetime(done <-chan struct{}, pid int) {
	crash := "crash-" + strconv.Itoa(pid)
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	limit := time.NewTimer(3 * guardFixtureLimit)
	defer limit.Stop()
	for {
		select {
		case <-done:
			return
		case <-limit.C:
			_ = unix.Kill(pid, unix.SIGKILL)
			return
		case <-poll.C:
			if f.has(crash) || !guardFixtureLockHeld(f.path("owner")) {
				_ = unix.Kill(pid, unix.SIGKILL)
				return
			}
		}
	}
}

func (f guardFixture) runGuard(ctx context.Context) int {
	if f.has("hold-sync") || f.has("hold-proof-sync") {
		defer state.SetSyncFolderForTest(func(path string) error {
			var record guardFixtureRecord
			ours := path == filepath.Dir(f.journal()) && f.read("runner/start.json", &record) && record.SupervisorPID == os.Getpid()
			if ours && f.has("hold-sync") && !f.has("record-synced") && record.Phase == "guarded" && !record.GroupGone {
				if !f.write("before-sync", true) || !guardFixtureWait(ctx, func() bool { return f.has("allow-sync") }) {
					return errors.New("fixture journal sync was interrupted")
				}
				if err := syncGuardFixtureDirectory(path); err != nil {
					return err
				}
				if !f.write("record-synced", true) {
					return errors.New("could not mark the completed fixture journal sync")
				}
				return nil
			}
			if ours && f.has("hold-proof-sync") && record.GroupGone && !f.has("proof-synced") {
				if !f.write("before-proof-sync", true) || !guardFixtureWait(ctx, func() bool { return f.has("allow-proof-sync") }) {
					return errors.New("fixture exit-proof sync was interrupted")
				}
				if err := syncGuardFixtureDirectory(path); err != nil {
					return err
				}
				if !f.write("proof-synced", true) {
					return errors.New("could not mark the completed fixture exit-proof sync")
				}
				return nil
			}
			return syncGuardFixtureDirectory(path)
		})()
	}
	if f.has("hold-termination") {
		beforeGuardTermination = func(ctx context.Context) error {
			if !f.write("before-termination", true) || !guardFixtureWait(ctx, func() bool { return f.has("allow-termination") }) {
				return errors.New("fixture termination barrier was interrupted")
			}
			return nil
		}
	}
	if f.has("hold-adapter-start") {
		beforeGuardAdapterStartForTest = func() {
			if !f.write("before-adapter-start", true) || !guardFixtureWait(ctx, func() bool { return f.has("allow-adapter-start") }) {
				f.write("fixture-failed", true)
			}
		}
	}
	if f.has("observe-final-census") {
		seen := false
		guardFinalCensusForTest = func(live bool, err error) (bool, error) {
			if !seen {
				seen = true
				return true, nil
			}
			if !f.has("final-census-rechecked") && !f.write("final-census-rechecked", true) {
				f.write("fixture-failed", true)
			}
			return live, err
		}
	}
	return GuardMain()
}

func syncGuardFixtureDirectory(path string) error {
	folder, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(folder.Sync(), folder.Close())
}

func (f guardFixture) spec() (guardSpec, bool) {
	file, err := os.Open(f.path("helper"))
	if err != nil {
		return guardSpec{}, false
	}
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	if errors.Join(err, file.Close()) != nil {
		return guardSpec{}, false
	}
	members := make(map[string][32]byte)
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	for _, name := range []string{"adapter", "companion", "override"} {
		path := f.path(name)
		members[path] = digest
		if f.has("change-adapter") && name == "adapter" {
			// Keep an executable adapter so a bypass reaches its marker.
			wrong := digest
			wrong[0] ^= 1
			members[path] = wrong
		} else if f.has("change-" + name) {
			// Replace this member without changing the other launch inputs.
			if os.WriteFile(path+".replacement", []byte("changed fixture member\n"), 0o500) != nil || os.Rename(path+".replacement", path) != nil {
				return guardSpec{}, false
			}
		}
	}
	dir, err := os.Open(f.path("checkout"))
	if err != nil {
		return guardSpec{}, false
	}
	if f.has("check-launch") {
		if os.Rename(f.path("checkout"), f.path("held")) != nil || os.Mkdir(f.path("checkout"), 0o700) != nil {
			_ = dir.Close()
			return guardSpec{}, false
		}
	}
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + f.root, "USER=fixture", "LOGNAME=fixture", "SHELL=/bin/sh",
		"LANG=C", "LANGUAGE=C", "LC_MESSAGES=C", "TERM=dumb", "TMPDIR=" + f.root, "TMP=" + f.root,
		"TEMP=" + f.root, "TZ=UTC", "GUARD_FIXTURE_UNRELATED=placeholder", "CLAUDE_CODE_EXECUTABLE=/unverified-fixture"}
	if f.has("relative-path") {
		env[0] = "PATH=/usr/bin:relative:/bin"
	}
	return guardSpec{
		Helper: f.path("helper"), Directory: dir, JournalPath: f.journal(), Env: env,
		Launch: adapterLaunch{
			Program: f.path("adapter"), Args: []string{"guard-fixture-adapter"}, Version: "fixture",
			Members: members, ClaudeOverride: f.path("override"),
		},
	}, true
}

func (f guardFixture) runRunner(ctx context.Context) int {
	spec, ok := f.spec()
	if !ok {
		f.write("fixture-failed", true)
		return 91
	}
	defer spec.Directory.Close()
	process, err := startGuard(ctx, spec)
	if err != nil && process == nil && f.has("relative-path") {
		f.write("runner-rejected", true)
		return 0
	}
	if errors.Is(err, errGuardAdapter) && process == nil && f.has("hold-adapter-start") {
		f.write("runner-rejected", true)
		return 0
	}
	if err != nil || process == nil || process.Input == nil || process.Output == nil {
		f.write("fixture-failed", true)
		return 91
	}
	defer process.Input.Close()
	defer process.Output.Close()
	if !f.write("runner-ack", true) {
		return 91
	}
	if f.has("check-launch") {
		const reply = "fixture reply\n"
		data := make([]byte, len(reply))
		if _, err := io.WriteString(process.Input, "fixture query\n"); err != nil {
			return 91
		}
		if _, err := io.ReadFull(process.Output, data); err != nil || string(data) != reply || !f.write("streams-checked", true) {
			f.write("fixture-failed", true)
			return 91
		}
	}
	if !guardFixtureWait(ctx, func() bool { return f.has("stop") || f.has("probe-group") }) {
		return 91
	}
	if f.has("stop") {
		if process.Stop() != nil {
			f.write("fixture-failed", true)
			return 91
		}
	} else {
		probe, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		if process.GroupGone(probe) == nil {
			f.write("probe-claimed-absence", true)
		}
		cancel()
		f.write("probe-finished", true)
	}
	if process.GroupGone(ctx) != nil {
		f.write("fixture-failed", true)
		return 91
	}
	if f.has("check-launch") {
		data, err := io.ReadAll(io.LimitReader(process.Output, 512))
		if err != nil || len(data) != 0 {
			f.write("unexpected-output", true)
		}
	}
	for _, member := range []string{"adapter-ready", "child-ready"} {
		var pid int
		if !f.read(member, &pid) || f.live(pid) {
			f.write("live-at-group-proof", true)
		}
	}
	if !f.write("group-proven", true) {
		return 91
	}
	return 0
}

func (f guardFixture) runAdapter(ctx context.Context) int {
	entry := guardFixtureAdapterEntry{PID: os.Getpid(), GuardPID: os.Getppid(), RecordSynced: f.has("record-synced")}
	// The Go runtime keeps an interrupt or a hangup that a program starts with ignored, and
	// reports it here. It installs its own handler for the termination signal in any case, so the
	// leader, also a Go program, gives the adapter the default for that one regardless.
	for _, shutdown := range []struct {
		name   string
		signal unix.Signal
	}{{"interrupt", unix.SIGINT}, {"hangup", unix.SIGHUP}, {"termination", unix.SIGTERM}, {"quit", unix.SIGQUIT}} {
		if signal.Ignored(shutdown.signal) {
			entry.IgnoredSignals = append(entry.IgnoredSignals, shutdown.name)
		}
	}
	entry.SearchPathOK = true
	if path, present := os.LookupEnv("PATH"); present {
		for _, name := range strings.Split(path, string(os.PathListSeparator)) {
			entry.SearchPathOK = entry.SearchPathOK && filepath.IsAbs(name)
		}
	}
	if f.has("check-launch") {
		here, err := os.Stat(".")
		held, heldErr := os.Stat(f.path("held"))
		entry.DirectoryOK = err == nil && heldErr == nil && os.SameFile(here, held)
		want := map[string]string{
			"PATH": "/usr/bin:/bin", "HOME": f.root, "USER": "fixture", "LOGNAME": "fixture", "SHELL": "/bin/sh",
			"LANG": "C", "LANGUAGE": "C", "LC_MESSAGES": "C", "TERM": "dumb", "TMPDIR": f.root, "TMP": f.root,
			"TEMP": f.root, "TZ": "UTC", "CLAUDE_CODE_EXECUTABLE": f.path("override"),
			"CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR": "1",
			"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS":     "1",
			"CLAUDE_CODE_DISABLE_WORKFLOWS":            "1", "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS": "0",
			"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1", "ENABLE_CLAUDEAI_MCP_SERVERS": "false", "DISABLE_AUTOUPDATER": "1",
		}
		entry.EnvironmentOK = len(os.Environ()) == len(want)
		for name, value := range want {
			if os.Getenv(name) != value {
				entry.EnvironmentOK = false
			}
		}
	}
	if !f.write("adapter-entered", entry) {
		return 91
	}
	child := exec.Command(f.path("helper"), "guard-fixture-child")
	child.Env = []string{"GORACE=atexit_sleep_ms=0"}
	if child.Start() != nil {
		return 91
	}
	go func() { _ = child.Wait() }()
	if !guardFixtureWait(ctx, func() bool { return f.has("child-ready") }) || !f.write("adapter-ready", os.Getpid()) {
		return 91
	}
	if f.has("check-launch") {
		query := make([]byte, len("fixture query\n"))
		if _, err := io.ReadFull(os.Stdin, query); err != nil || !bytes.Equal(query, []byte("fixture query\n")) {
			return 91
		}
		_, _ = io.WriteString(os.Stderr, "fixture standard error\n")
		_, _ = io.WriteString(os.Stdout, "fixture reply\n")
	}
	if !guardFixtureWait(ctx, func() bool { return f.has("exit-adapter") }) {
		return 91
	}
	return 0
}

func (f guardFixture) runUnrelated(ctx context.Context) int {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, unix.SIGTERM, unix.SIGINT, unix.SIGHUP)
	defer signal.Stop(signals)
	if !f.write("unrelated-ready", os.Getpid()) || !guardFixtureWait(ctx, func() bool { return f.has("check-unrelated") }) {
		return 91
	}
	select {
	case <-signals:
		f.write("unrelated-signalled", true)
	default:
	}
	if !f.write("unrelated-responsive", true) {
		return 91
	}
	select {
	case <-signals:
		f.write("unrelated-signalled", true)
	case <-ctx.Done():
	}
	return 0
}
