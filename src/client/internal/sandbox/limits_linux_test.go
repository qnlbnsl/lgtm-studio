package sandbox

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	gib = uint64(1) << 30
	mib = uint64(1) << 20
)

// TestLimitArithmetic checks rules 51f to 51h.
func TestLimitArithmetic(t *testing.T) {
	t.Parallel()
	// The reserve is 2 GiB, or a fifth of the memory when that is more.
	for total, want := range map[uint64]uint64{4 * gib: 2 * gib, 10 * gib: 2 * gib, 64 * gib: 64 * gib / 5} {
		if got := memoryReserve(total); got != want {
			t.Errorf("memoryReserve(%d) = %d, want %d", total, got, want)
		}
	}
	if got := memoryMax(64 * gib); got != 64*gib-64*gib/5 {
		t.Errorf("memoryMax(64 GiB) = %d", got)
	}
	if got := memoryMax(gib); got != 512*mib {
		t.Errorf("memoryMax of a machine smaller than the reserve = %d, want one agent's floor", got)
	}
	total := 64 * gib
	cases := []struct {
		used, available uint64
		agents          int
		want            uint64
	}{
		// The slice's use plus the available memory minus the reserve.
		{used: 4 * gib, available: 40 * gib, agents: 2, want: 4*gib + 40*gib - memoryReserve(total)},
		// Other work took the memory: the share shrinks to the floor of 512 MiB for each agent.
		{used: 1 * gib, available: 3 * gib, agents: 3, want: 3 * 512 * mib},
		// Never above the hard limit.
		{used: 30 * gib, available: 60 * gib, agents: 1, want: memoryMax(total)},
		// Without a running agent, the floor is one agent's.
		{used: 0, available: 0, agents: 0, want: 512 * mib},
	}
	for _, c := range cases {
		if got := memoryHigh(total, c.used, c.available, c.agents); got != c.want {
			t.Errorf("memoryHigh(%d, %d, %d) = %d, want %d", c.used, c.available, c.agents, got, c.want)
		}
	}
	for cpus, want := range map[int]uint32{1: 100, 2: 100, 8: 700, 32: 3100} {
		if got := cpuQuotaPercent(cpus); got != want {
			t.Errorf("cpuQuotaPercent(%d) = %d, want %d", cpus, got, want)
		}
	}
	// Facts go again when memory_high moved by more than a tenth.
	for _, c := range []struct {
		before, after uint64
		want          bool
	}{{10 * gib, 10*gib + gib/2, false}, {10 * gib, 12 * gib, true}, {10 * gib, 8 * gib, true}, {0, gib, true}} {
		if got := LimitsChanged(Limits{MemoryHigh: c.before}, Limits{MemoryHigh: c.after}); got != c.want {
			t.Errorf("LimitsChanged(%d, %d) = %v, want %v", c.before, c.after, got, c.want)
		}
	}
}

// TestLimiterSetsTheSlice runs the limiter against a stand-in of systemctl and of /proc/meminfo.
func TestLimiterSetsTheSlice(t *testing.T) {
	t.Parallel()
	meminfo := filepath.Join(t.TempDir(), "meminfo")
	writeFile(t, meminfo, "MemTotal:       67108864 kB\nMemFree:         1000 kB\nMemAvailable:   41943040 kB\n")
	var calls [][]string
	limiter := &Limiter{
		Slice: "lgtm-agents.slice", MemInfo: meminfo, CPUs: 8,
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			if slices.Contains(args, "show") {
				return []byte(fmt.Sprintf("%d\n", 4*gib)), nil
			}
			return nil, nil
		},
	}
	limits, err := limiter.Start(context.Background(), 2)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	total := 64 * gib
	want := Limits{MemoryMax: memoryMax(total), MemoryHigh: 4*gib + 40*gib - memoryReserve(total), CPUQuotaPercent: 700}
	if limits != want {
		t.Errorf("Start = %+v, want %+v", limits, want)
	}
	var set []string
	for _, call := range calls {
		if call[0] == "systemctl" && slices.Contains(call, "set-property") {
			if !slices.Contains(call, "--user") || !slices.Contains(call, "--runtime") || !slices.Contains(call, "lgtm-agents.slice") {
				t.Errorf("set-property call %v", call)
			}
			set = append(set, strings.Join(call[slices.Index(call, "lgtm-agents.slice")+1:], " "))
		}
	}
	joined := strings.Join(set, " ")
	for _, property := range []string{
		fmt.Sprintf("MemoryMax=%d", want.MemoryMax), "MemorySwapMax=0", "CPUWeight=50", "CPUQuota=700%",
		fmt.Sprintf("MemoryHigh=%d", want.MemoryHigh),
	} {
		if !strings.Contains(joined, property) {
			t.Errorf("properties %q lack %s", joined, property)
		}
	}

	// Other work takes memory: the next tick lowers MemoryHigh to the floor.
	writeFile(t, meminfo, "MemTotal:       67108864 kB\nMemAvailable:   1048576 kB\n")
	calls = nil
	limits, err = limiter.Tick(context.Background(), 2)
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if limits.MemoryHigh != 4*gib+gib-memoryReserve(total) && limits.MemoryHigh != 2*512*mib {
		t.Errorf("Tick = %+v", limits)
	}
	if limits.MemoryHigh >= want.MemoryHigh {
		t.Errorf("MemoryHigh did not shrink: %d", limits.MemoryHigh)
	}
	if len(calls) == 0 || !strings.Contains(strings.Join(calls[len(calls)-1], " "), fmt.Sprintf("MemoryHigh=%d", limits.MemoryHigh)) {
		t.Errorf("the tick set %v", calls)
	}
}

// TestLimiterWrapsInAScope checks rule 51e: each sandbox starts in a user scope of the slice, and
// the session bus address does not reach inside.
func TestLimiterWrapsInAScope(t *testing.T) {
	t.Parallel()
	limiter := &Limiter{Slice: "lgtm-agents.slice", SystemdRun: "/usr/bin/systemd-run", Env: "/usr/bin/env"}
	wrapped := limiter.Wrap(Command{Path: "/usr/bin/bwrap", Args: []string{"/usr/bin/bwrap", "--unshare-pid", "--", "x"}})
	if wrapped.Path != "/usr/bin/systemd-run" {
		t.Errorf("Path = %q", wrapped.Path)
	}
	want := []string{"/usr/bin/systemd-run", "--user", "--scope", "--quiet", "--collect", "--slice=lgtm-agents.slice", "--",
		"/usr/bin/env", "-u", "DBUS_SESSION_BUS_ADDRESS", "-u", "XDG_RUNTIME_DIR", "/usr/bin/bwrap", "--unshare-pid", "--", "x"}
	if !slices.Equal(wrapped.Args, want) {
		t.Errorf("Args = %v\nwant %v", wrapped.Args, want)
	}
	var none *Limiter
	if plain := none.Wrap(Command{Path: "/b", Args: []string{"/b"}}); plain.Path != "/b" {
		t.Errorf("a machine without limits wraps nothing: %+v", plain)
	}
}

// TestProbeRunsInTheAgentsSlice runs the probe in a real bubblewrap inside a user scope of a slice
// of its own, on a machine with a systemd user session. The slice's properties are runtime ones
// and are reverted at the end.
func TestProbeRunsInTheAgentsSlice(t *testing.T) {
	// Serial. This test stops and reverts a slice in the systemd user manager.
	opts := probeLayout(t, testBubblewrap(t))
	limiter := NewLimiter()
	if !limiter.Available(context.Background()) {
		t.Skip("no systemd user session")
	}
	nonce, err := probeNonce()
	if err != nil {
		t.Fatal(err)
	}
	limiter.Slice = "lgtm-test-" + nonce + ".slice"
	t.Cleanup(func() {
		_, _ = limiter.run(context.Background(), limiter.Systemctl, "--user", "stop", limiter.Slice)
		_, _ = limiter.run(context.Background(), limiter.Systemctl, "--user", "revert", limiter.Slice)
	})
	opts.Limiter = limiter
	result := Probe(context.Background(), opts)
	if result.State != StateWorks || result.Limits == nil || result.Limits.MemoryHigh == 0 || result.Limits.MemoryMax == 0 {
		t.Fatalf("Probe = %+v, limits %+v; want Works with limits", result, result.Limits)
	}
	out, err := limiter.run(context.Background(), limiter.Systemctl, "--user", "show", "-p", "MemoryHigh,CPUWeight,MemorySwapMax", limiter.Slice)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fmt.Sprintf("MemoryHigh=%d", result.Limits.MemoryHigh), "CPUWeight=50", "MemorySwapMax=0"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the slice shows %q, want %s", out, want)
		}
	}
}
