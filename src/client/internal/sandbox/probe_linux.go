package sandbox

import (
	"errors"
	"os"
	"strconv"
	"strings"
)

// checkProcesses is the fifth check of rule 32 on Linux: the process list holds only the probe and
// the processes that it descends from inside the sandbox.
func checkProcesses() error {
	own := map[int]bool{}
	for pid := os.Getpid(); pid > 0 && !own[pid]; {
		own[pid] = true
		parent, err := parentOf(pid)
		if err != nil {
			return err
		}
		pid = parent
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return errors.New("the process list is unreadable")
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		if !own[pid] {
			// A process that ended between the listing and now is not a stranger.
			if _, err := os.Stat("/proc/" + entry.Name()); err == nil {
				return errors.New("the process list holds another process: " + entry.Name())
			}
		}
	}
	return nil
}

// parentOf reads the parent of a process from /proc. The parent of the first process is 0.
func parentOf(pid int) (int, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0, errors.New("the status of a process is unreadable")
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "PPid:"); ok {
			return strconv.Atoi(strings.TrimSpace(value))
		}
	}
	return 0, errors.New("a process has no parent in its status")
}
