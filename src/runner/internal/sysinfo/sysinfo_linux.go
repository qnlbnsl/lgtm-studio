//go:build linux

package sysinfo

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

// procDir holds meminfo and loadavg. Tests change it.
var procDir = "/proc"

// ReadFacts reads the facts of this machine.
func ReadFacts(runnerVersion string) (Facts, error) {
	total, _, err := readMeminfo()
	if err != nil {
		return Facts{}, err
	}
	limits := readLimits(total, total)
	facts, err := machineFacts(OSLinux, runnerVersion, limits.memory)
	facts.Cores = uint32(max(1.0, limits.cpus))
	return facts, err
}

// ReadLoad reads the load of this machine.
func ReadLoad() (Load, error) {
	total, available, err := readMeminfo()
	if err != nil {
		return Load{}, err
	}
	data, err := os.ReadFile(filepath.Join(procDir, "loadavg"))
	if err != nil {
		return Load{}, err
	}
	load, err := parseLoadavg(string(data))
	if err != nil {
		return Load{}, err
	}
	limits := readLimits(total, available)
	// Preview and database services can be siblings of this process.
	// A quiet runner alone says little about the disk they share.
	var disk *uint32
	for dir := limits.group; dir != ""; dir = filepath.Dir(dir) {
		if value := diskPressure(filepath.Join(dir, "io.pressure")); value != nil && (disk == nil || *value > *disk) {
			disk = value
		}
		if dir == groupRoot || dir == filepath.Dir(dir) {
			break
		}
	}
	if disk == nil {
		disk = diskPressure(filepath.Join(procDir, "pressure/io"))
	}
	reserved := workload.ReservedThreads()
	return Load{
		CPUPercent:          limits.cpuUse(load),
		MemoryPercent:       limits.memoryUse,
		DiskPressurePercent: disk,
		ReservedThreads:     reserved,
		WorkerCores:         limits.workerCores(reserved),
	}, nil
}

func readMeminfo() (total, available uint64, err error) {
	data, err := os.ReadFile(filepath.Join(procDir, "meminfo"))
	if err != nil {
		return 0, 0, err
	}
	return parseMeminfo(string(data))
}

// The "some" line measures the fraction of time at least one task waited
// for I/O. Skip unavailable or malformed readings.
func diskPressure(paths ...string) *uint32 {
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for line := range strings.SplitSeq(string(b), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[0] != "some" {
				continue
			}
			for _, field := range fields[1:] {
				if raw, ok := strings.CutPrefix(field, "avg10="); ok {
					value, err := strconv.ParseFloat(raw, 64)
					if err == nil && value >= 0 && value <= 100 {
						percent := uint32(math.Round(value))
						return &percent
					}
				}
			}
		}
	}
	return nil
}
