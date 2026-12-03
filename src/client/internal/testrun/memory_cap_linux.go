//go:build linux

package testrun

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// sliceName is the systemd slice of every process of a part (rule 64). systemd reads the dash as
// a level, so its control group is lgtm.slice/lgtm-tests.slice.
const sliceName = "lgtm-tests.slice"

// cgroupRoot is where the kernel shows the control groups.
const cgroupRoot = "/sys/fs/cgroup"

// systemdCallLimit bounds one call of systemctl or systemd-run.
const systemdCallLimit = 10 * time.Second

// memoryCap runs the processes of one part inside the slice, whose MemoryMax is the cap of the
// part and whose MemorySwapMax is 0.
type memoryCap struct {
	env []string
	// group is the slice's control group folder, from which the runner reads how many processes
	// the cap ended.
	group  string
	holder *exec.Cmd
}

// memoryCapSupported says whether this runner can cap the memory of a run: it has a systemd user
// session whose manager may set the memory of its units (rule 66).
func memoryCapSupported(ctx context.Context, env []string) bool {
	if lookPath("systemd-run", env) == "" || lookPath("systemctl", env) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, systemdCallLimit)
	defer cancel()
	out, err := systemdCommand(ctx, env, "systemctl", "--user", "show", "--property=ControlGroup", "--value").Output()
	manager := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(manager, "/") {
		return false
	}
	controls, err := os.ReadFile(filepath.Join(cgroupRoot, manager, "cgroup.subtree_control"))
	return err == nil && containsWord(string(controls), "memory")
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
func startMemoryCap(ctx context.Context, env []string, capBytes uint64) (*memoryCap, error) {
	m := &memoryCap{env: env}
	holder := systemdCommand(context.WithoutCancel(ctx), env, "systemd-run", m.scopeArgs("sleep", "2147483647")...)
	holder.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := holder.Start(); err != nil {
		return nil, fmt.Errorf("testrun: could not start the holder of the slice: %w", err)
	}
	m.holder = holder
	callCtx, cancel := context.WithTimeout(ctx, systemdCallLimit)
	defer cancel()
	set := systemdCommand(callCtx, env, "systemctl", "--user", "set-property", "--runtime", sliceName,
		"MemoryMax="+strconv.FormatUint(capBytes, 10), "MemorySwapMax=0")
	if out, err := set.CombinedOutput(); err != nil {
		m.stop()
		return nil, fmt.Errorf("testrun: could not set the cap of the slice: %v: %s", err, bytes.TrimSpace(out))
	}
	// The holder's scope appears in the slice a moment after it starts.
	for range 50 {
		out, err := systemdCommand(callCtx, env, "systemctl", "--user", "show", "--property=ControlGroup", "--value", sliceName).Output()
		group := strings.TrimSpace(string(out))
		if err == nil && strings.HasPrefix(group, "/") {
			if _, err := os.Stat(filepath.Join(cgroupRoot, group, "memory.events")); err == nil {
				m.group = filepath.Join(cgroupRoot, group)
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
	return nil, fmt.Errorf("testrun: the slice %s did not appear", sliceName)
}

func (m *memoryCap) scopeArgs(argv ...string) []string {
	// The scope runs without the session bus address, so that a browser cannot move itself out of
	// the slice (rule 65), and without the runtime folder, which only systemd-run needs.
	return append([]string{"--user", "--scope", "--quiet", "--collect", "--slice=" + sliceName, "--",
		"env", "-u", "XDG_RUNTIME_DIR", "-u", "DBUS_SESSION_BUS_ADDRESS"}, argv...)
}

// wrap runs argv inside a scope of the slice.
func (m *memoryCap) wrap(argv []string) []string {
	return append([]string{"systemd-run"}, m.scopeArgs(argv...)...)
}

// oomKills returns how many processes the cap of the slice ended so far.
func (m *memoryCap) oomKills() uint64 {
	if m == nil || m.group == "" {
		return 0
	}
	file, err := os.Open(filepath.Join(m.group, "memory.events"))
	if err != nil {
		return 0
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		name, value, _ := strings.Cut(scanner.Text(), " ")
		if name == "oom_kill" {
			n, _ := strconv.ParseUint(value, 10, 64)
			return n
		}
	}
	return 0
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

// systemdCommand runs a program of systemd with the client's environment, which holds the runtime
// folder that the user's service manager needs, and without the session bus address.
func systemdCommand(ctx context.Context, env []string, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = withoutVariable(env, "DBUS_SESSION_BUS_ADDRESS")
	cmd.WaitDelay = time.Second
	return cmd
}

func withoutVariable(env []string, name string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if !strings.HasPrefix(entry, name+"=") {
			out = append(out, entry)
		}
	}
	return out
}

func containsWord(text, word string) bool {
	for _, field := range strings.Fields(text) {
		if field == word {
			return true
		}
	}
	return false
}
