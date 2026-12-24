package previews

import "golang.org/x/sys/windows"

// A preview is already bound to the runner's lifetime by a job object.
func watchParent() {}

func groupAlive(pid int) bool {
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	state, err := windows.WaitForSingleObject(proc, 0)
	return err == nil && state == uint32(windows.WAIT_TIMEOUT)
}
