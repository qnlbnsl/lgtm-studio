package sysinfo

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

var groupRoot = "/sys/fs/cgroup"
var affinityCount = func() int {
	var mask unix.CPUSet
	if unix.SchedGetaffinity(0, &mask) == nil && mask.Count() > 0 {
		return mask.Count()
	}
	return runtime.NumCPU()
}

type limits struct {
	cpus            float64
	permitted       int
	memory          uint64
	memoryUse       uint32
	group, cpuGroup string
}

// A unified hierarchy can cap a whole tenant while its individual services
// have no explicit limits. Read each visible ancestor up to the mount.
func readLimits(memory, available uint64) limits {
	allowed := max(1, affinityCount())
	cap := limits{cpus: float64(allowed), permitted: allowed, memory: memory, memoryUse: memoryPercent(memory, available)}
	data, err := os.ReadFile(filepath.Join(procDir, "self/cgroup"))
	if err != nil {
		return cap
	}
	for line := range strings.Lines(string(data)) {
		path, ok := strings.CutPrefix(strings.TrimSpace(line), "0::/")
		if !ok {
			continue
		}
		cap.group = filepath.Join(groupRoot, filepath.Clean("/"+path))
		if _, err := os.Stat(cap.group); err != nil {
			cap.group = groupRoot
		}
		// A container can be limited to a CPU set with an unlimited
		// quota. Its host's runnable queue includes unrelated processors.
		if stat, err := os.ReadFile(filepath.Join(procDir, "stat")); err == nil && bytes.Count(stat, []byte("\ncpu")) > allowed {
			cap.cpuGroup = cap.group
		}
		for dir := cap.group; ; dir = filepath.Dir(dir) {
			cpu, _ := os.ReadFile(filepath.Join(dir, "cpu.max"))
			if fields := strings.Fields(string(cpu)); len(fields) == 2 {
				quota, _ := strconv.ParseUint(fields[0], 10, 64)
				period, _ := strconv.ParseUint(fields[1], 10, 64)
				if quota > 0 && period > 0 {
					if n := float64(quota) / float64(period); n <= cap.cpus {
						cap.cpus, cap.cpuGroup = n, dir
					}
				}
			}
			if limit, ok := number(dir, "memory.max"); ok && limit > 0 && limit <= memory {
				cap.memory = min(cap.memory, limit)
				if used, ok := number(dir, "memory.current"); ok {
					// Inactive file pages can be reclaimed by the kernel.
					cache, _ := statistic(dir, "memory.stat", "inactive_file")
					used -= min(used, cache)
					cap.memoryUse = max(cap.memoryUse, memoryPercent(limit, limit-min(used, limit)))
				}
			}
			if dir == groupRoot || dir == filepath.Dir(dir) {
				break
			}
		}
		break
	}
	return cap
}

func number(dir, name string) (uint64, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	return n, err == nil
}

type cpuSample struct {
	mu    sync.Mutex
	group string
	at    time.Time
	usage uint64
	cpus  float64
}

var previous cpuSample

func (s *cpuSample) measure(group string, at time.Time, usage uint64, cpus float64) (uint32, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	elapsed := at.Sub(s.at).Microseconds()
	before := s.usage
	valid := s.group == group && s.cpus == cpus && elapsed > 0 && usage >= before
	s.group, s.at, s.usage, s.cpus = group, at, usage, cpus
	if !valid {
		return 0, false
	}
	return uint32(min(100.0, math.Round(100*float64(usage-before)/float64(elapsed)/cpus))), true
}

func statistic(dir, file, name string) (uint64, bool) {
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return 0, false
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == name {
			n, err := strconv.ParseUint(fields[1], 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// The system load average includes work outside a restricted guest.
// Until the next sample, values above 100 omit CPU from the heartbeat.
func (c limits) cpuUse(load float64) uint32 {
	if c.cpuGroup == "" {
		return cpuPercent(load/c.cpus, 1)
	}
	if usage, ok := statistic(c.cpuGroup, "cpu.stat", "usage_usec"); ok {
		if n, ok := previous.measure(c.cpuGroup, time.Now(), usage, c.cpus); ok {
			return n
		}
	}
	return 101
}

// A CPU quota limits time across the entire allowed set. Reserving a
// physical core does not consume the same amount of that quota.
func (c limits) workerCores(reserved uint32) uint32 {
	return max(1, min(uint32(c.cpus), uint32(c.permitted)-min(uint32(c.permitted), reserved)))
}
