package runner

import (
	"errors"
	"os"
	"slices"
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

// guardProcMounts reads the mounts that this process sees. Tests replace it.
var guardProcMounts = func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") }

// procShowsEveryProcess reports whether the /proc that this process sees lists every process of
// the host. A /proc mounted with hidepid hides the processes of other accounts, or refuses to show
// their state, unless this process belongs to the group that the mount option gid names. The last
// /proc in the mount table is the one on top.
func procShowsEveryProcess(mountinfo []byte, groups []int) bool {
	shows := false
	for _, line := range strings.Split(string(mountinfo), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[4] != "/proc" {
			continue
		}
		// The optional fields end with a lone "-", which the file system type and its options follow.
		end := slices.Index(fields, "-")
		if end < 0 || len(fields) < end+4 || fields[end+1] != "proc" {
			shows = false
			continue
		}
		hidden, exempt := false, -1
		for _, option := range strings.Split(fields[end+3], ",") {
			key, value, _ := strings.Cut(option, "=")
			switch key {
			case "hidepid":
				hidden = value != "0" && value != "off"
			case "gid":
				if id, err := strconv.Atoi(value); err == nil {
					exempt = id
				}
			}
		}
		shows = !hidden || exempt >= 0 && slices.Contains(groups, exempt)
	}
	return shows
}

// nativeGuardCensus lists the members of a group from /proc. A census of a /proc that may hide a
// member is refused: a member of another account can survive a group's SIGKILL, and a census that
// cannot see it would prove the group gone while it lives.
func nativeGuardCensus(group int) ([]guardMember, error) {
	mountinfo, err := guardProcMounts()
	groups, groupsErr := unix.Getgroups()
	if err != nil || groupsErr != nil || !procShowsEveryProcess(mountinfo, append(groups, unix.Getegid())) {
		return nil, errGuardUnproved
	}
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

func disableAntigravityEcho(terminal *os.File) error {
	fd := int(terminal.Fd())
	settings, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	settings.Lflag &^= unix.ECHO | unix.ECHONL
	return unix.IoctlSetTermios(fd, unix.TCSETS, settings)
}
