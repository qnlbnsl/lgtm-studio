//go:build linux

package testrun

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// cgroupRoot is where the kernel shows the control groups.
const cgroupRoot = "/sys/fs/cgroup"

// systemdCallLimit bounds one call of systemctl or systemd-run.
const systemdCallLimit = 10 * time.Second

// memoryCap runs the processes of one part inside the slice, whose MemoryMax is the cap of the
// part and whose MemorySwapMax is 0.
type memoryCap struct {
	slice string
	env   []string
	// group is the slice's control group folder, from which the runner reads how many processes
	// the cap ended.
	group  string
	holder *exec.Cmd
}

// memoryCapSupported says whether this runner can cap the memory of a run: it has a systemd user
// session whose manager may set the memory of its units (rule 66).
func memoryCapSupported(ctx context.Context, env []string) bool {
	if lookPath("systemd-run", env) == "" || lookPath("systemctl", env) == "" || lookPath("env", env) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, systemdCallLimit)
	defer cancel()
	out, err := systemdCommand(ctx, env, "systemctl", "--user", "show", "--property=ControlGroup", "--value").Output()
	manager := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(manager, "/") {
		return false
	}
	controls, err := os.ReadFile(filepath.Join(cgroupRoot, manager, "cgroup.controllers"))
	if err != nil || !containsWord(string(controls), "memory") {
		return false
	}
	// A user manager can be running without support for the scope policy that records a kill.
	probe := systemdCommand(ctx, env, "systemd-run", "--user", "--scope", "--quiet", "--collect",
		"--property=OOMPolicy=stop", "--", lookPath("true", env))
	return probe.Run() == nil
}

// memoryCapBytes is the cap of a runner with memoryBytes: its memory minus 2 gibibytes, or 80
// percent of it when that is less (rule 64).
func memoryCapBytes(memoryBytes uint64) uint64 {
	const reserve = 2 << 30
	percent := memoryBytes / 5 * 4
	if memoryBytes > reserve && memoryBytes-reserve < percent {
		return memoryBytes - reserve
	}
	return percent
}

// startMemoryCap sets the slice's limits and keeps the slice alive for the part with a holder
// process, so that its counters stay readable between items.
func startMemoryCap(ctx context.Context, env []string, capBytes uint64, state string) (*memoryCap, error) {
	// The kernel enforces limits in pages. Round down so the applied value stays within the cap.
	page := uint64(os.Getpagesize())
	capBytes -= capBytes % page
	if capBytes == 0 {
		return nil, fmt.Errorf("testrun: the memory cap of the runner is smaller than a page")
	}
	limit := strconv.FormatUint(capBytes, 10)
	// Each runner runs one part at a time. A separate runner under the same
	// user must never lower another agent supervisor's cap or share its kill counters.
	// Reuse the same unit across jobs and restarts of this runner.
	id := sha256.Sum256([]byte(state))
	sliceName := fmt.Sprintf("lgtm-tests%x.slice", id[:12])
	m := &memoryCap{env: env, slice: sliceName}
	holder := systemdCommand(context.WithoutCancel(ctx), env, "systemd-run", m.scopeArgs("", "sleep", "2147483647")...)
	holder.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := holder.Start(); err != nil {
		return nil, fmt.Errorf("testrun: could not start the holder of the slice: %w", err)
	}
	m.holder = holder
	callCtx, cancel := context.WithTimeout(ctx, systemdCallLimit)
	defer cancel()
	set := systemdCommand(callCtx, env, "systemctl", "--user", "set-property", "--runtime", sliceName,
		"MemoryMax="+limit, "MemorySwapMax=0")
	if out, err := set.CombinedOutput(); err != nil {
		m.stop()
		return nil, fmt.Errorf("testrun: could not set the cap of the slice: %v: %s", err, bytes.TrimSpace(out))
	}
	// The holder's scope appears in the slice a moment after it starts.
	for range 50 {
		out, err := systemdCommand(callCtx, env, "systemctl", "--user", "show", "--property=ControlGroup", "--value", sliceName).Output()
		group := strings.TrimSpace(string(out))
		if err == nil && strings.HasPrefix(group, "/") && group != "/" {
			path := filepath.Join(cgroupRoot, group)
			if hasMemoryLimits(path, limit) {
				m.group = path
				return m, nil
			}
		}
		select {
		case <-callCtx.Done():
		case <-time.After(100 * time.Millisecond):
		}
		if callCtx.Err() != nil {
			break
		}
	}
	m.stop()
	return nil, fmt.Errorf("testrun: the slice %s did not show the configured memory and swap limits", sliceName)
}

func hasMemoryLimits(group, limit string) bool {
	memory, memErr := os.ReadFile(filepath.Join(group, "memory.max"))
	swap, swapErr := os.ReadFile(filepath.Join(group, "memory.swap.max"))
	return memErr == nil && swapErr == nil && strings.TrimSpace(string(memory)) == limit && strings.TrimSpace(string(swap)) == "0"
}

func (m *memoryCap) scopeArgs(unit string, argv ...string) []string {
	args := []string{"--user", "--scope", "--quiet", "--slice=" + m.slice}
	if unit == "" {
		args = append(args, "--collect")
	} else {
		// Failed scopes stay loaded until the launcher has read their result.
		args = append(args, "--unit="+unit, "--property=MemoryAccounting=yes", "--property=OOMPolicy=stop")
	}
	// The scope runs without the session bus address, so that a browser cannot move itself out of
	// the slice (rule 65), and without the runtime folder, which only systemd-run needs.
	args = append(args, "--", lookPath("env", m.env), "-u", "XDG_RUNTIME_DIR", "-u", "DBUS_SESSION_BUS_ADDRESS")
	return append(args, argv...)
}

// wrap runs argv inside a scope of the slice.
func (m *memoryCap) wrap(argv []string) ([]string, string) {
	unit := "lgtm-test-" + rand.Text() + ".scope"
	return append([]string{lookPath("systemd-run", m.env)}, m.scopeArgs(unit, argv...)...), unit
}

// capEvents counts out-of-memory conditions raised by the slice's own memory limit.
func (m *memoryCap) capEvents() uint64 {
	data, err := os.ReadFile(filepath.Join(m.group, "memory.events.local"))
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "oom "); ok {
			n, _ := strconv.ParseUint(value, 10, 64)
			return n
		}
	}
	return 0
}

// scopeEndedAtCap uses the scope's own result to identify the victim. A sibling can fail its
// assertions during the same interval without being the process that the limit ended.
func (m *memoryCap) scopeEndedAtCap(ctx context.Context, unit string) bool {
	ctx, cancel := context.WithTimeout(ctx, systemdCallLimit)
	defer cancel()
	for range 3 {
		out, err := systemdCommand(ctx, m.env, "systemctl", "--user", "show", unit, "--property=Result", "--value").Output()
		if err != nil {
			return false
		}
		if result := strings.TrimSpace(string(out)); result == "oom-kill" {
			// Wait for the scope to finish stopping before clearing its failed state.
			_ = systemdCommand(ctx, m.env, "systemctl", "--user", "stop", unit).Run()
			_ = systemdCommand(ctx, m.env, "systemctl", "--user", "reset-failed", unit).Run()
			return true
		} else if result != "success" {
			return false
		}
		// The process can exit before the service manager sees the kernel's notification.
		select {
		case <-ctx.Done():
			return false
		case <-time.After(25 * time.Millisecond):
		}
	}
	return false
}

// dockerParent names the slice for a Docker daemon using the cgroupfs driver.
func (m *memoryCap) dockerParent() string {
	return strings.TrimPrefix(m.group, cgroupRoot)
}

func (m *memoryCap) containsProcess(pid string) bool {
	number, err := strconv.Atoi(pid)
	if err != nil || number <= 0 {
		return false
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(number), "cgroup"))
	if err != nil {
		return false
	}
	return strings.HasPrefix(string(data), "0::"+m.dockerParent()+"/")
}

// Check the effective kernel limits before handing the database to the suite.
// Docker may accept limits on a host that cannot enforce them.
func (m *memoryCap) databaseCapped(pid string, limit uint64) bool {
	if limit == 0 {
		return m.containsProcess(pid)
	}
	n, err := strconv.Atoi(pid)
	if err != nil || n <= 0 {
		return false
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(n), "cgroup"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if group, ok := strings.CutPrefix(line, "0::/"); ok && filepath.IsLocal(group) && group != "." {
			return hasMemoryLimits(filepath.Join(cgroupRoot, group), strconv.FormatUint(limit, 10))
		}
	}
	return false
}

// stop ends the holder. The slice stays with its limits for the next part.
func (m *memoryCap) stop() {
	if m == nil || m.holder == nil {
		return
	}
	killGroup(m.holder.Process.Pid)
	_ = m.holder.Wait()
	m.holder = nil
}

// systemdCommand runs a program of systemd with the runner's environment, which holds the runtime
// folder that the user's service manager needs, and without the session bus address.
func systemdCommand(ctx context.Context, env []string, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, lookPath(name, env), args...)
	cmd.Env = withoutVariable(env, "DBUS_SESSION_BUS_ADDRESS")
	cmd.WaitDelay = time.Second
	return cmd
}

func containsWord(text, word string) bool {
	for _, field := range strings.Fields(text) {
		if field == word {
			return true
		}
	}
	return false
}

func (m *memoryCap) peakBytes() uint64 {
	if m.group == "" {
		return 0
	}
	raw, err := os.ReadFile(filepath.Join(m.group, "memory.peak"))
	if err != nil {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
