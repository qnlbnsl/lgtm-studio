package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SliceName is the systemd user slice of every agent of the machine (rule 51e).
const SliceName = "lgtm-agents.slice"

// LimitInterval is how often the limiter follows the machine's free memory (rule 51g).
const LimitInterval = 10 * time.Second

const (
	gibibyte = uint64(1) << 30
	mebibyte = uint64(1) << 20
	// agentFloor is the least MemoryHigh for each running agent.
	agentFloor = 512 * mebibyte
	// cpuWeight is half of systemd's default weight, so that other work gets processors first.
	cpuWeight = 50
)

// Limiter keeps the limits of the agents' slice (rules 51e to 51h). A nil limiter stands for a
// machine without a systemd user session, whose agents run without limits (rule 51j).
type Limiter struct {
	// Slice is the slice's name. Empty means SliceName.
	Slice string
	// MemInfo is the file of the machine's memory. Empty means /proc/meminfo.
	MemInfo string
	// CPUs is the number of processors. Zero means runtime.NumCPU.
	CPUs int
	// SystemdRun, Systemctl and Env are the programs. Empty means the name, found on the search path.
	SystemdRun, Systemctl, Env string
	// Run runs a program and returns its standard output. Nil means os/exec.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)

	mu   sync.Mutex
	last Limits
}

// NewLimiter returns the limiter of this machine, or nil when systemd-run or systemctl is missing.
func NewLimiter() *Limiter {
	l := &Limiter{}
	for _, program := range []struct {
		dst  *string
		name string
	}{{&l.SystemdRun, "systemd-run"}, {&l.Systemctl, "systemctl"}, {&l.Env, "env"}} {
		path, err := exec.LookPath(program.name)
		if err != nil {
			return nil
		}
		*program.dst = path
	}
	return l
}

// Available reports whether the user's systemd manager runs, so that scopes and slices work.
func (l *Limiter) Available(ctx context.Context) bool {
	if l == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// is-system-running exits with an error for a degraded manager, which still runs scopes.
	out, _ := l.run(ctx, l.program(l.Systemctl, "systemctl"), "--user", "is-system-running")
	switch strings.TrimSpace(string(out)) {
	case "running", "degraded", "starting", "initializing":
		return true
	}
	return false
}

// Start sets the fixed limits of the slice and its first MemoryHigh.
func (l *Limiter) Start(ctx context.Context, agents int) (Limits, error) {
	if l == nil {
		return Limits{}, ErrNoLimits
	}
	info, err := l.memory()
	if err != nil {
		return Limits{}, err
	}
	limits := Limits{MemoryMax: memoryMax(info.total), CPUQuotaPercent: cpuQuotaPercent(l.cpus())}
	if err := l.setProperties(ctx,
		"MemoryMax="+strconv.FormatUint(limits.MemoryMax, 10), "MemorySwapMax=0",
		"CPUWeight="+strconv.Itoa(cpuWeight), fmt.Sprintf("CPUQuota=%d%%", limits.CPUQuotaPercent),
	); err != nil {
		return Limits{}, err
	}
	l.mu.Lock()
	l.last = limits
	l.mu.Unlock()
	return l.Tick(ctx, agents)
}

// Tick sets the slice's MemoryHigh to its use plus the available memory minus the reserve, never
// below the floor of the running agents (rule 51g), and returns the limits as now set.
func (l *Limiter) Tick(ctx context.Context, agents int) (Limits, error) {
	if l == nil {
		return Limits{}, ErrNoLimits
	}
	info, err := l.memory()
	if err != nil {
		return Limits{}, err
	}
	used, err := l.sliceUse(ctx)
	if err != nil {
		return Limits{}, err
	}
	high := memoryHigh(info.total, used, info.available, agents)
	if err := l.setProperties(ctx, "MemoryHigh="+strconv.FormatUint(high, 10)); err != nil {
		return Limits{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last.MemoryHigh = high
	if l.last.MemoryMax == 0 {
		l.last.MemoryMax, l.last.CPUQuotaPercent = memoryMax(info.total), cpuQuotaPercent(l.cpus())
	}
	return l.last, nil
}

// Loop follows the free memory every LimitInterval until ctx ends, and calls changed when the
// limits moved enough to send Facts again.
func (l *Limiter) Loop(ctx context.Context, agents func() int, changed func(Limits)) {
	if l == nil {
		return
	}
	l.mu.Lock()
	reported := l.last
	l.mu.Unlock()
	ticker := time.NewTicker(LimitInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		count := 0
		if agents != nil {
			count = agents()
		}
		limits, err := l.Tick(ctx, count)
		if err == nil && LimitsChanged(reported, limits) {
			reported = limits
			if changed != nil {
				changed(limits)
			}
		}
	}
}

// Wrap starts a command in a user scope of the slice, without the session bus address and the
// user's runtime folder inside (rules 15 and 51e). A nil limiter returns the command as it is.
func (l *Limiter) Wrap(command Command) Command {
	if l == nil {
		return command
	}
	systemdRun := l.program(l.SystemdRun, "systemd-run")
	args := []string{systemdRun, "--user", "--scope", "--quiet", "--collect", "--slice=" + l.slice(), "--",
		l.program(l.Env, "env"), "-u", "DBUS_SESSION_BUS_ADDRESS", "-u", "XDG_RUNTIME_DIR"}
	args = append(args, command.Args...)
	return Command{Path: systemdRun, Args: args, ExtraFiles: command.ExtraFiles}
}

// ControlProgram returns the systemctl program that reads an agent scope's ending.
func (l *Limiter) ControlProgram() string { return l.program(l.Systemctl, "systemctl") }

func (l *Limiter) setProperties(ctx context.Context, properties ...string) error {
	args := append([]string{"--user", "set-property", "--runtime", l.slice()}, properties...)
	_, err := l.run(ctx, l.program(l.Systemctl, "systemctl"), args...)
	return err
}

// sliceUse reads the memory that the slice uses. An inactive slice uses none.
func (l *Limiter) sliceUse(ctx context.Context) (uint64, error) {
	out, err := l.run(ctx, l.program(l.Systemctl, "systemctl"), "--user", "show", "-p", "MemoryCurrent", "--value", l.slice())
	if err != nil {
		return 0, err
	}
	text := strings.TrimSpace(string(out))
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		// systemd prints [not set] or infinity for a slice without accounting yet.
		return 0, nil
	}
	return value, nil
}

func (l *Limiter) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if l.Run != nil {
		return l.Run(ctx, name, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.Bytes(), err
}

func (l *Limiter) program(path, name string) string {
	if path != "" {
		return path
	}
	return name
}

func (l *Limiter) slice() string {
	if l.Slice != "" {
		return l.Slice
	}
	return SliceName
}

func (l *Limiter) cpus() int {
	if l.CPUs > 0 {
		return l.CPUs
	}
	return runtime.NumCPU()
}

type memoryInfo struct{ total, available uint64 }

// memory reads MemTotal and MemAvailable, which /proc/meminfo gives in kibibytes.
func (l *Limiter) memory() (memoryInfo, error) {
	path := l.MemInfo
	if path == "" {
		path = "/proc/meminfo"
	}
	file, err := os.Open(path)
	if err != nil {
		return memoryInfo{}, err
	}
	defer file.Close()
	var info memoryInfo
	found := 0
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		var dst *uint64
		switch fields[0] {
		case "MemTotal:":
			dst = &info.total
		case "MemAvailable:":
			dst = &info.available
		default:
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return memoryInfo{}, err
		}
		*dst = value * 1024
		found++
	}
	if found != 2 || info.total == 0 {
		return memoryInfo{}, errors.New("sandbox: no MemTotal or MemAvailable in " + path)
	}
	return info, scanner.Err()
}

// memoryReserve is the memory kept for the rest of the machine: 2 GiB, or a fifth of the memory
// when that is more (rule 51f).
func memoryReserve(total uint64) uint64 {
	return max(2*gibibyte, total/5)
}

// memoryMax is the slice's hard limit: the machine's memory minus the reserve. A machine smaller
// than the reserve and one agent's floor still gives one agent its floor.
func memoryMax(total uint64) uint64 {
	reserve := memoryReserve(total)
	if total <= reserve+agentFloor {
		return agentFloor
	}
	return total - reserve
}

// memoryHigh is the slice's use plus the available memory minus the reserve, at least 512 MiB for
// each running agent, and at most the hard limit (rule 51g).
func memoryHigh(total, used, available uint64, agents int) uint64 {
	high := uint64(0)
	if budget, reserve := used+available, memoryReserve(total); budget > reserve {
		high = budget - reserve
	}
	high = max(high, agentFloor*uint64(max(agents, 1)))
	return min(high, memoryMax(total))
}

// cpuQuotaPercent is the number of processors minus one, times 100 percent, and at least 100
// percent (rule 51h).
func cpuQuotaPercent(cpus int) uint32 {
	return uint32(max(cpus-1, 1)) * 100
}
