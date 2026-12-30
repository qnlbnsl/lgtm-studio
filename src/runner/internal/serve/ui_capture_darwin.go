package serve

import "golang.org/x/sys/unix"

func captureIdentity(info *unix.KinfoProc) captureProcess {
	return captureProcess{int(info.Proc.P_pid), int(info.Eproc.Ppid), int(info.Eproc.Pgid), uint64(info.Proc.P_starttime.Nano())}
}

func captureProcesses() (map[int]captureProcess, error) {
	list, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	processes := make(map[int]captureProcess)
	for i := range list {
		if list[i].Proc.P_starttime.Sec > 0 {
			p := captureIdentity(&list[i])
			processes[p.pid] = p
		}
	}
	return processes, err
}

func (p captureProcess) kill() error {
	target := p.pid
	if p.group == p.pid {
		target = -p.pid
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", p.pid)
	if err != nil {
		return err
	}
	if captureIdentity(info) != p {
		return unix.ESRCH
	}
	// macOS takes a number, so keep the check next to the signal (issue 2620).
	return unix.Kill(target, unix.SIGKILL)
}
