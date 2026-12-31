// Package workload starts heavy child processes without using the core
// reserved for the runner, the network and the host.
package workload

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

func siblingsOf(cpu int) string {
	data, err := os.ReadFile("/sys/devices/system/cpu/cpu" + strconv.Itoa(cpu) + "/topology/thread_siblings_list")
	if err != nil {
		return ""
	}
	return string(data)
}

// Linux exposes logical processors as comma-separated numbers or ranges.
func parseList(list string) unix.CPUSet {
	var mask unix.CPUSet
	for pair := range strings.SplitSeq(strings.TrimSpace(list), ",") {
		a, b, span := strings.Cut(pair, "-")
		first, err := strconv.Atoi(a)
		if err != nil || first < 0 {
			return unix.CPUSet{}
		}
		last := first
		if span {
			last, err = strconv.Atoi(b)
		}
		if err != nil || last < first || last >= len(mask)*strconv.IntSize {
			return unix.CPUSet{}
		}
		for cpu := first; cpu <= last; cpu++ {
			mask.Set(cpu)
		}
	}
	return mask
}

// Pick the first complete core within the runner's current affinity. A
// container can have access to only part of a core. Never widen its mask.
func workerMask(allowed unix.CPUSet, siblings func(int) string) unix.CPUSet {
	for cpu := 0; cpu < len(allowed)*strconv.IntSize; cpu++ {
		if !allowed.IsSet(cpu) {
			continue
		}
		core := parseList(siblings(cpu))
		if !core.IsSet(cpu) {
			continue
		}
		worker := allowed
		for i, bits := range core {
			worker[i] &^= bits
		}
		if worker.Count() > 0 && allowed.Count()-worker.Count() == core.Count() {
			return worker
		}
	}
	return allowed
}

var denied atomic.Bool

// ReservedThreads never changes affinity on the runner's heartbeat path.
// A failed launch probe disables the claim until a later launch succeeds.
func ReservedThreads() uint32 {
	var allowed unix.CPUSet
	if denied.Load() || unix.SchedGetaffinity(0, &allowed) != nil || allowed.Count() < 2 {
		return 0
	}
	worker := workerMask(allowed, siblingsOf)
	return uint32(allowed.Count() - worker.Count())
}

// Start gives only the child the narrower mask. A goroutine that exits
// locked retires its thread. This avoids pinning any future runner work
// to an old mask after the container's CPU permissions change.
func Start(cmd *exec.Cmd) error {
	return start(cmd, unix.SchedSetaffinity)
}

func start(cmd *exec.Cmd, set func(int, *unix.CPUSet) error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		var allowed unix.CPUSet
		narrowed := false
		if unix.SchedGetaffinity(0, &allowed) == nil && allowed.Count() > 1 {
			worker := workerMask(allowed, siblingsOf)
			if worker != allowed {
				narrowed = set(0, &worker) == nil
				denied.Store(!narrowed)
			}
		}
		// A sandbox can attach its lifetime to its launching Linux
		// thread. Keep that thread until exit without reaping the
		// process. The caller still owns Wait and its exit status.
		hold := slices.Contains(cmd.Args, "--die-with-parent") || cmd.SysProcAttr != nil && cmd.SysProcAttr.Pdeathsig != 0
		if !narrowed && !hold {
			runtime.UnlockOSThread()
		}
		err := cmd.Start()
		if err != nil || !hold {
			done <- err
			return
		}
		pid := cmd.Process.Pid
		done <- nil
		var info unix.Siginfo
		for unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil) == unix.EINTR {
		}
	}()
	return <-done
}
