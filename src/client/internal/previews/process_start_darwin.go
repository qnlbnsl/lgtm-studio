package previews

import "golang.org/x/sys/unix"

// processStart reads the kernel's start time in nanoseconds on macOS. It returns zero if the
// start time could not be read.
func processStart(pid int) uint64 {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid || info.Proc.P_starttime.Sec <= 0 {
		return 0
	}
	return uint64(info.Proc.P_starttime.Nano())
}
