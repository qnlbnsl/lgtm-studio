// Package winjob owns the process tree of a Windows command. A job controls
// lifetime only. It does not restrict filesystem or network access.
package winjob

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job owns a single non-inheritable handle. Closing it also ends descendants
// when the owner crashes, without looking up potentially recycled process IDs.
type Job struct {
	mu     sync.Mutex
	handle windows.Handle
}

// New creates an empty job. Close it even if the command fails to start.
func New() (*Job, error) {
	handle, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	return &Job{handle: handle}, nil
}

// Assign attaches a suspended process to the job.
func (j *Job) Assign(process windows.Handle) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return os.ErrClosed
	}
	return windows.AssignProcessToJobObject(j.handle, process)
}

// os/exec releases the primary thread handle before returning. Resume via
// the process handle, which remains pinned throughout assignment and resume.
var resumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// Start starts cmd suspended, binds the whole tree before the first instruction
// runs, and makes CommandContext cancellation terminate the job. The caller
// must call cmd.Wait and close the returned job.
func Start(cmd *exec.Cmd) (*Job, error) {
	if err := resumeProcess.Find(); err != nil {
		return nil, err
	}
	job, err := New()
	if err != nil {
		return nil, err
	}
	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.CreationFlags |= windows.CREATE_SUSPENDED
	cmd.SysProcAttr = &attr
	ready := make(chan struct{})
	if cmd.Cancel != nil {
		cmd.Cancel = func() error {
			<-ready
			return job.Kill()
		}
	}
	if err := cmd.Start(); err != nil {
		job.Close()
		return nil, err
	}
	var setup error
	err = cmd.Process.WithHandle(func(raw uintptr) {
		setup = job.Assign(windows.Handle(raw))
		if setup == nil {
			status, _, _ := resumeProcess.Call(raw)
			if status != 0 {
				setup = windows.NTStatus(status)
			}
		}
	})
	close(ready)
	if err == nil {
		err = setup
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = job.Close()
		_ = cmd.Wait()
		return nil, err
	}
	return job, nil
}

// Kill terminates the processes in the job. The handle stays open for Empty.
func (j *Job) Kill() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return os.ErrClosed
	}
	return windows.TerminateJobObject(j.handle, 1)
}

// Empty reports whether all processes in the job have exited.
func (j *Job) Empty() (bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return false, os.ErrClosed
	}
	// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION from winnt.h.
	var info struct {
		user, kernel, periodUser, periodKernel int64
		faults, total, active, terminated      uint32
	}
	err := windows.QueryInformationJobObject(j.handle, windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return err == nil && info.active == 0, err
}

func (j *Job) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return nil
	}
	handle := j.handle
	j.handle = 0
	return windows.CloseHandle(handle)
}

// ProcessIDs returns a snapshot for monitoring. Never signal these IDs without
// rechecking membership through the same process handle.
func (j *Job) ProcessIDs() ([]int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return nil, os.ErrClosed
	}
	// JOBOBJECT_BASIC_PROCESS_ID_LIST has two DWORDs and a variable array of ULONG_PTR.
	for n := 32; n <= 1<<20; n *= 2 {
		ids := make([]uintptr, n+2)
		err := windows.QueryInformationJobObject(j.handle, windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&ids[0])), uint32(len(ids))*uint32(unsafe.Sizeof(ids[0])), nil)
		if err == windows.ERROR_MORE_DATA {
			continue
		}
		if err != nil {
			return nil, err
		}
		header := (*[2]uint32)(unsafe.Pointer(&ids[0]))
		if header[1] > uint32(n) || header[0] != header[1] {
			continue
		}
		result := make([]int, header[1])
		offset := 8 / int(unsafe.Sizeof(ids[0]))
		for i := range result {
			result[i] = int(ids[i+offset])
		}
		return result, nil
	}
	return nil, windows.ERROR_MORE_DATA
}

var isProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

// KillChildren terminates the current members except the runner itself.
func (j *Job) KillChildren(runner int) error {
	ids, err := j.ProcessIDs()
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return os.ErrClosed
	}
	for _, pid := range ids {
		if pid == runner {
			continue
		}
		proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(pid))
		if err == windows.ERROR_INVALID_PARAMETER {
			continue
		}
		if err != nil {
			return err
		}
		var belongs int32
		ok, _, checkErr := isProcessInJob.Call(uintptr(proc), uintptr(j.handle), uintptr(unsafe.Pointer(&belongs)))
		if ok == 0 {
			windows.CloseHandle(proc)
			return checkErr
		}
		if belongs != 0 {
			err = windows.TerminateProcess(proc, 1)
		}
		windows.CloseHandle(proc)
		if err != nil {
			return err
		}
	}
	return nil
}

// PeakBytes returns the peak committed memory of the supervised process tree.
func (j *Job) PeakBytes() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if windows.QueryInformationJobObject(j.handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil) != nil {
		return 0
	}
	return uint64(info.PeakJobMemoryUsed)
}
