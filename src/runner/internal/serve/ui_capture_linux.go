package serve

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func captureProcesses() (map[int]captureProcess, error) {
	entries, err := os.ReadDir("/proc")
	processes := make(map[int]captureProcess)
	for _, entry := range entries {
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil {
			continue
		}
		p, readErr := captureProcessAt(pid)
		if readErr == nil {
			processes[pid] = p
		} else if !errors.Is(readErr, os.ErrNotExist) && !errors.Is(readErr, unix.ESRCH) {
			err = readErr
		}
	}
	return processes, err
}

func captureProcessAt(pid int) (captureProcess, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return captureProcess{}, err
	}
	// The command in parentheses may itself contain spaces and parentheses.
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	fields := strings.Fields(text[end+1:])
	if end < 0 || len(fields) < 20 {
		return captureProcess{}, unix.EINVAL
	}
	parent, e1 := strconv.Atoi(fields[1])
	group, e2 := strconv.Atoi(fields[2])
	start, e3 := strconv.ParseUint(fields[19], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || start == 0 {
		return captureProcess{}, unix.EINVAL
	}
	return captureProcess{pid, parent, group, start}, nil
}

func (p captureProcess) kill() error {
	// Pin the process before comparing it with the snapshot. Reuse of its
	// number after the comparison cannot redirect the signal.
	fd, err := unix.PidfdOpen(p.pid, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	now, err := captureProcessAt(p.pid)
	if err != nil {
		return err
	}
	if now != p {
		return unix.ESRCH
	}
	if p.group == p.pid {
		const pidfdSignalProcessGroup = 1 << 2 // PIDFD_SIGNAL_PROCESS_GROUP since Linux 6.9.
		err := unix.PidfdSendSignal(fd, unix.SIGKILL, nil, pidfdSignalProcessGroup)
		if err != unix.EINVAL {
			return err
		}
		// Older kernels can only signal each verified process separately.
	}
	return unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
}
