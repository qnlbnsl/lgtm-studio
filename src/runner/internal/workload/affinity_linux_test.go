package workload

import (
	"bytes"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func cpuMask(ids ...int) unix.CPUSet {
	var mask unix.CPUSet
	for _, cpu := range ids {
		mask.Set(cpu)
	}
	return mask
}

func TestWholeCore(t *testing.T) {
	siblings := map[int]string{0: "0,4\n", 4: "0,4", 1: "1,5", 5: "1,5", 2: "2-3", 3: "2-3"}
	for _, tc := range []struct {
		name          string
		allowed, want unix.CPUSet
	}{
		{"first", cpuMask(0, 1, 4, 5), cpuMask(1, 5)},
		{"partial first", cpuMask(0, 1, 5), cpuMask(0)},
		{"range", cpuMask(2, 3, 4), cpuMask(4)},
		{"one core", cpuMask(0, 4), cpuMask(0, 4)},
		{"one thread", cpuMask(3), cpuMask(3)},
		{"no complete core", cpuMask(1, 4), cpuMask(1, 4)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := workerMask(tc.allowed, func(cpu int) string { return siblings[cpu] }); got != tc.want {
				t.Errorf("Got %v, want %v", got, tc.want)
			}
		})
	}
	for _, bad := range []string{"", "-1", "0,", "0-5000000000", "0-", "-1-2", "x", "0-1-2", "0-1,", "4-2", "0,8"} {
		all := cpuMask(0, 1, 2, 3)
		if got := workerMask(all, func(int) string { return bad }); got != all {
			t.Errorf("Restricted with invalid topology %q", bad)
		}
	}
}

func TestChildAffinity(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var before, after unix.CPUSet
	if err := unix.SchedGetaffinity(0, &before); err != nil {
		t.Skip(err)
	}
	want := workerMask(before, siblingsOf)
	count := uint32(before.Count() - want.Count())
	if got := ReservedThreads(); got != count {
		t.Fatalf("Reported %d reserved threads, want %d", got, count)
	}
	if count == 0 {
		t.Skip("No complete core can be reserved.")
	}
	// Both the child and its descendant inherit the mask from the first
	// instruction. Each process reads its own kernel status.
	var out bytes.Buffer
	cmd := exec.Command("/bin/sh", "-c", `grep '^Cpus_allowed_list:' /proc/$$/status; grep '^Cpus_allowed_list:' /proc/self/status`)
	cmd.Stdout = &out
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if len(lines) != 2 {
		t.Fatal(out.String())
	}
	for _, line := range lines {
		_, ids, ok := bytes.Cut(line, []byte(":"))
		if !ok || parseList(string(ids)) != want {
			t.Fatalf("child mask %s, want %v", line, want)
		}
	}
	if err := Start(exec.Command(t.TempDir() + "/missing")); !os.IsNotExist(err) {
		t.Fatalf("lost start error: %v", err)
	}
	if err := unix.SchedGetaffinity(0, &after); err != nil || after != before {
		t.Fatalf("Changed runner mask: %v, %v", after, err)
	}
}

func TestAffinityDenied(t *testing.T) {
	if ReservedThreads() == 0 {
		t.Skip("No complete core.")
	}
	defer denied.Store(false)
	cmd := exec.Command("/bin/true")
	if err := start(cmd, func(int, *unix.CPUSet) error { return unix.EPERM }); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if ReservedThreads() != 0 {
		t.Fatal("Reported a reservation that the kernel denied.")
	}
}

// Bubblewrap runs jobs with --die-with-parent. Linux sends that signal
// when the launching thread exits, even if its process is still running.
func TestChildWithParentDeathSignal(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(int, *unix.CPUSet) error
	}{
		{"normal", unix.SchedSetaffinity},
		{"denied", func(int, *unix.CPUSet) error { return unix.EPERM }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer denied.Store(false)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			cmd := exec.Command("/bin/sh", "-c", "sleep 0.1", "--die-with-parent")
			cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
			if err := start(cmd, tc.set); err != nil {
				t.Fatal(err)
			}
			// A concurrent launch can retire its thread even when this
			// job itself could not narrow its mask.
			other := exec.Command("/bin/true")
			if err := Start(other); err != nil {
				t.Error(err)
			} else if err := other.Wait(); err != nil {
				t.Error(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("The launching thread vanished while the child ran: %v", err)
			}
		})
	}
}
