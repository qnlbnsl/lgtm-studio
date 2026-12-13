package sysinfo

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel              = windows.NewLazySystemDLL("kernel32.dll")
	memoryStatus        = kernel.NewProc("GlobalMemoryStatusEx")
	systemTimes         = kernel.NewProc("GetSystemTimes")
	cpuMu               sync.Mutex
	lastIdle, lastTotal uint64
)

// The layout matches MEMORYSTATUSEX. Its size goes in the first field.
type memoryStatusEx struct {
	Length, Load                                                                         uint32
	Total, Available, TotalPage, AvailablePage, TotalVirtual, AvailableVirtual, Extended uint64
}

func memory() (memoryStatusEx, error) {
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	if ok, _, err := memoryStatus.Call(uintptr(unsafe.Pointer(&m))); ok == 0 {
		return m, err
	}
	return m, nil
}

func ReadFacts(version string) (Facts, error) {
	m, err := memory()
	if err != nil {
		return Facts{}, err
	}
	return machineFacts(OSWindows, version, m.Total)
}

func ReadLoad() (Load, error) {
	m, err := memory()
	if err != nil {
		return Load{}, err
	}
	cpuMu.Lock()
	defer cpuMu.Unlock()
	var idle, kernelTime, user uint64
	if ok, _, err := systemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&user))); ok == 0 {
		return Load{}, err
	}
	// Kernel time includes idle time. The first sample covers time since boot.
	total := kernelTime + user
	span, rest := total-lastTotal, idle-lastIdle
	lastIdle, lastTotal = idle, total
	var busy uint32
	if span > 0 && rest <= span {
		busy = uint32(100 * (span - rest) / span)
	}
	return Load{CPUPercent: busy, MemoryPercent: m.Load}, nil
}
