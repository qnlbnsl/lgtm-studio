package runner

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func nativeGuardBoot() (string, error) {
	boot, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil || boot == "" {
		return "", errGuardUnproved
	}
	return boot, nil
}

func nativeGuardProcess(pid int) (guardProcessInfo, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid || info.Proc.P_starttime.Sec <= 0 {
		return guardProcessInfo{}, errGuardUnproved
	}
	return guardProcessInfo{
		parent: int(info.Eproc.Ppid),
		group:  int(info.Eproc.Pgid),
		start:  uint64(info.Proc.P_starttime.Nano()),
		exited: info.Proc.P_stat == darwinGuardZombie,
	}, nil
}

const darwinGuardZombie = 5 // SZOMB in the Darwin process header.

func watchGuardExit(pid int) (func() (bool, error), func(), error) {
	queue, err := unix.Kqueue()
	if err != nil {
		return nil, nil, err
	}
	unix.CloseOnExec(queue)
	closeQueue := func() { _ = unix.Close(queue) }
	change := unix.Kevent_t{
		Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT,
	}
	if _, err := unix.Kevent(queue, []unix.Kevent_t{change}, nil, nil); err != nil {
		closeQueue()
		return nil, nil, err
	}
	exited := false
	return func() (bool, error) {
		if exited {
			return true, nil
		}
		var events [1]unix.Kevent_t
		timeout := unix.Timespec{}
		for {
			n, err := unix.Kevent(queue, nil, events[:], &timeout)
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil {
				return false, err
			}
			if n == 0 {
				return false, nil
			}
			event := events[0]
			if event.Ident != uint64(pid) || event.Filter != unix.EVFILT_PROC ||
				event.Flags&unix.EV_ERROR != 0 || event.Fflags&unix.NOTE_EXIT == 0 {
				return false, errGuardUnproved
			}
			exited = true
			return true, nil
		}
	}, closeQueue, nil
}

func nativeGuardCensus(group int) ([]guardMember, error) {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", group)
	if err != nil {
		return nil, err
	}
	members := make([]guardMember, 0, len(processes))
	for _, process := range processes {
		if int(process.Eproc.Pgid) != group {
			return nil, errGuardUnproved
		}
		members = append(members, guardMember{
			pid:    int(process.Proc.P_pid),
			start:  uint64(process.Proc.P_starttime.Nano()),
			exited: process.Proc.P_stat == darwinGuardZombie,
		})
	}
	return members, nil
}

func disableAntigravityEcho(terminal *os.File) error {
	fd := int(terminal.Fd())
	settings, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return err
	}
	settings.Lflag &^= unix.ECHO | unix.ECHONL
	return unix.IoctlSetTermios(fd, unix.TIOCSETA, settings)
}
