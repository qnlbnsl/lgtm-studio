package runner

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestGuardSignalZombieGroup checks the signal decision of the supervisor for
// a group whose members have all exited and wait to be reaped. macOS refuses
// to signal such a group with EPERM. Each case starts a real child in its own
// group, so the decision meets the real census of the platform.
func TestGuardSignalZombieGroup(t *testing.T) {
	// Serial. This case changes the shared guardKill setting.
	t.Run("a refusal for a group of zombies counts as gone", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startSignalTestGroup(t, true)
		stubGuardKill(t, true, unix.EPERM)
		if err := group.signal(unix.SIGKILL); err != nil {
			t.Error("a refused signal to a group of zombies did not count as gone")
		}
	})

	// The decision signals again until the kill limit of five seconds passes,
	// so this case takes that long.
	t.Run("a refusal for a group with a live member does not count as gone", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startSignalTestGroup(t, false)
		stubGuardKill(t, true, unix.EPERM)
		if err := group.signal(unix.SIGKILL); !errors.Is(err, errGuardUnproved) {
			t.Error("a refused signal counted as gone although the group has a live member")
		}
	})

	// macOS also refuses while the last member is exiting, before the census
	// sees it as a zombie.
	t.Run("a refusal for an exiting member counts as gone once it is a zombie", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startSignalTestGroup(t, false)
		stubGuardKill(t, true, unix.EPERM)
		// The child dies at the second refusal, so the first census surely finds it live.
		calls := 0
		guardKill = func(int, unix.Signal) error {
			calls++
			if calls == 2 {
				if err := unix.Kill(group.pid, unix.SIGKILL); err != nil {
					t.Error("could not kill the child of the signal test")
				}
			}
			return unix.EPERM
		}
		if err := group.signal(unix.SIGTERM); err != nil {
			t.Error("a refused signal did not count as gone after the exiting member became a zombie")
		}
		if calls < 2 {
			t.Error("the decision did not signal again after the census found the exiting member")
		}
	})

	t.Run("another error for a group of zombies does not count as gone", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startSignalTestGroup(t, true)
		stubGuardKill(t, true, unix.EINVAL)
		if err := group.signal(unix.SIGKILL); !errors.Is(err, errGuardUnproved) {
			t.Error("an error other than the refusal of macOS counted as gone")
		}
	})

	t.Run("a refusal stays a failure where the kernel signals zombies", func(t *testing.T) {
		// Serial. This case changes the shared guardKill setting.
		group := startSignalTestGroup(t, true)
		stubGuardKill(t, false, unix.EPERM)
		if err := group.signal(unix.SIGKILL); !errors.Is(err, errGuardUnproved) {
			t.Error("a refused signal counted as gone on a platform that signals a group of zombies")
		}
	})

	t.Run("the kernel's own answer for a group of zombies counts as gone", func(t *testing.T) {
		// Serial. This case sends real signals to a zombie process group.
		group := startSignalTestGroup(t, true)
		if err := group.signal(unix.SIGTERM); err != nil {
			t.Error("the first signal to a group of zombies did not count as gone")
		}
		if err := group.signal(unix.SIGKILL); err != nil {
			t.Error("the last signal to a group of zombies did not count as gone")
		}
	})
}

// stubGuardKill makes every group signal fail with the given error, and sets
// whether the platform refuses to signal a group of zombies.
func stubGuardKill(t *testing.T, refusesZombies bool, answer error) {
	t.Helper()
	kill, refuses := guardKill, guardZombieGroupRefusesSignal
	t.Cleanup(func() { guardKill, guardZombieGroupRefusesSignal = kill, refuses })
	guardZombieGroupRefusesSignal = refusesZombies
	guardKill = func(int, unix.Signal) error { return answer }
}

// startSignalTestGroup starts a child of the test as the leader of its own
// group, and returns the supervisor's authority over that group. When zombie
// is true, the child is killed and left unreaped until the test ends.
func startSignalTestGroup(t *testing.T, zombie bool) ownedGuardGroup {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal("could not start the child of the signal test")
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = unix.Kill(pid, unix.SIGKILL)
		_ = cmd.Wait()
	})
	group, _, err := ownGuardGroup(pid)
	if err != nil {
		t.Fatal("the child of the signal test was not owned as a guard group")
	}
	if !zombie {
		return group
	}
	if err := unix.Kill(pid, unix.SIGKILL); err != nil {
		t.Fatal("could not kill the child of the signal test")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		process, err := nativeGuardProcess(pid)
		if err == nil && process.exited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the child of the signal test did not become a zombie")
		}
		time.Sleep(time.Millisecond)
	}
	live, err := guardGroupHasLiveMembers(pid)
	if err != nil || live {
		t.Fatal("the census still found a live member in the group of zombies")
	}
	return group
}
