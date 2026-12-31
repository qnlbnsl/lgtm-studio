// Package sysinfo reads the facts and the load of the machine the runner runs on.
package sysinfo

import (
	"os"
	"runtime"
)

// The names of the operating systems, as the contract spells them.
const (
	OSWindows = "Windows"
	OSLinux   = "Linux"
	OSMacOS   = "macOS"
)

// Facts are the values that rarely change on a machine.
type Facts struct {
	Hostname      string
	OS            string
	Arch          string
	Cores         uint32
	MemoryBytes   uint64
	RunnerVersion string
}

// Load is the pressure on the machine, including an optional disk pressure measurement.
type Load struct {
	CPUPercent          uint32
	MemoryPercent       uint32
	DiskPressurePercent *uint32
	ReservedThreads     uint32
	WorkerCores         uint32
}

func machineFacts(system, runnerVersion string, memoryBytes uint64) (Facts, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return Facts{}, err
	}
	return Facts{
		Hostname:      hostname,
		OS:            system,
		Arch:          runtime.GOARCH,
		Cores:         uint32(runtime.NumCPU()),
		MemoryBytes:   memoryBytes,
		RunnerVersion: runnerVersion,
	}, nil
}
