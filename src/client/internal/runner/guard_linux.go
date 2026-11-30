package runner

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func nativeGuardBoot() (string, error) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	boot := strings.TrimSpace(string(data))
	if err != nil || boot == "" {
		return "", errGuardUnproved
	}
	return boot, nil
}

func nativeGuardProcess(pid int) (guardProcessInfo, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return guardProcessInfo{}, err
	}
	// The command name can itself contain closing parentheses and spaces.
	end := strings.LastIndex(string(data), ") ")
	if end == -1 {
		return guardProcessInfo{}, errGuardUnproved
	}
	fields := strings.Fields(string(data[end+2:]))
	if len(fields) <= 19 {
		return guardProcessInfo{}, errGuardUnproved
	}
	parent, parentErr := strconv.Atoi(fields[1])
	group, groupErr := strconv.Atoi(fields[2])
	threads, threadsErr := strconv.Atoi(fields[17])
	start, startErr := strconv.ParseUint(fields[19], 10, 64)
	if parentErr != nil || groupErr != nil || threadsErr != nil || startErr != nil {
		return guardProcessInfo{}, errGuardUnproved
	}
	// The main thread can exit while the process still has live threads.
	exited := (fields[0] == "Z" || fields[0] == "X") && threads <= 1
	return guardProcessInfo{parent: parent, group: group, start: start, exited: exited}, nil
}

func watchGuardExit(pid int) (func() (bool, error), func(), error) {
	return func() (bool, error) {
		for {
			var info unix.Siginfo
			err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT|unix.WNOHANG, nil)
			if !errors.Is(err, unix.EINTR) {
				return info.Signo != 0, err
			}
		}
	}, func() {}, nil
}

func nativeGuardCensus(group int) ([]guardMember, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var members []guardMember
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		process, err := nativeGuardProcess(pid)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if process.group == group {
			members = append(members, guardMember{pid: pid, start: process.start, exited: process.exited})
		}
	}
	return members, nil
}
