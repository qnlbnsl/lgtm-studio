//go:build linux

package sysinfo

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReadOnLinux(t *testing.T) {
	// Serial. This case changes the shared procDir setting.
	old := procDir
	procDir = "testdata"
	t.Cleanup(func() { procDir = old })

	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	facts, err := ReadFacts("9.9.9-test")
	if err != nil {
		t.Fatalf("ReadFacts: %v", err)
	}
	if facts.OS != OSLinux {
		t.Errorf("OS is %q", facts.OS)
	}
	if facts.MemoryBytes != 16_777_216_000 {
		t.Errorf("MemoryBytes is %d", facts.MemoryBytes)
	}
	if facts.Cores != uint32(runtime.NumCPU()) {
		t.Errorf("Cores is %d", facts.Cores)
	}
	if facts.RunnerVersion != "9.9.9-test" {
		t.Errorf("RunnerVersion is %q", facts.RunnerVersion)
	}
	if facts.Hostname != host || facts.Hostname == "" {
		t.Errorf("Hostname is %q, want %q", facts.Hostname, host)
	}
	if facts.Arch != runtime.GOARCH {
		t.Errorf("Arch is %q", facts.Arch)
	}

	load, err := ReadLoad()
	if err != nil {
		t.Fatalf("ReadLoad: %v", err)
	}
	// The fixture holds a first load of 2.0 and a memory use of 75 percent.
	want := uint32(math.Min(100, math.Round(2.0/float64(runtime.NumCPU())*100)))
	if load.CPUPercent != want {
		t.Errorf("CPUPercent is %d, want %d", load.CPUPercent, want)
	}
	if load.MemoryPercent != 75 {
		t.Errorf("MemoryPercent is %d", load.MemoryPercent)
	}
}

func TestReadLoadFailsWithoutFiles(t *testing.T) {
	// Serial. This case changes the shared procDir setting.
	old := procDir
	procDir = t.TempDir()
	t.Cleanup(func() { procDir = old })
	if _, err := ReadLoad(); err == nil {
		t.Error("ReadLoad on an empty folder: want an error")
	}
	if _, err := ReadFacts("x"); err == nil {
		t.Error("ReadFacts on an empty folder: want an error")
	}
}

func TestDiskPressure(t *testing.T) {
	root := t.TempDir()
	group, host := root+"/group", root+"/host"
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(host, "some avg10=19.87 avg60=1.72 total=228384\nfull avg10=8.5 avg60=4.23 total=11090\n")
	for _, tc := range []struct {
		line string
		want uint32
	}{
		{"some avg10=0.00 avg60=0.12 total=200", 0},
		{"full avg10=19.00\nsome avg10=10.51", 11},
		{"some avg10=NaN", 20},
		{"some avg10=-1", 20},
		{"some avg10=101", 20},
		{"some avg60=0.00", 20},
	} {
		write(group, tc.line)
		if got := diskPressure(group, host); got == nil || *got != tc.want {
			t.Errorf("wrong pressure for %q, want %d", tc.line, tc.want)
		}
	}
	if diskPressure(group, root+"/missing") != nil {
		t.Fatal("Missing pressure reported as measured.")
	}
}

func TestContainerCapacity(t *testing.T) {
	root := t.TempDir()
	proc, groups := filepath.Join(root, "proc"), filepath.Join(root, "groups")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(proc+"/self/cgroup", "0::/tenant/runner\n")
	write(proc+"/meminfo", "MemTotal: 8192 kB\nMemAvailable: 6144 kB\n")
	write(proc+"/loadavg", "128.0 2.0 3.0 4/5 6\n")
	write(proc+"/stat", "cpu 1 2 3\n"+strings.Repeat("cpu0 1 2 3\n", 16))
	write(groups+"/tenant/memory.stat", "inactive_file 1048576\n")

	write(groups+"/tenant/cpu.max", "250000 100000")
	write(groups+"/tenant/runner/cpu.max", "max 100000")
	write(groups+"/tenant/memory.max", "4194304")
	write(groups+"/tenant/memory.current", "3145728")
	write(groups+"/tenant/runner/memory.max", "max")
	write(groups+"/tenant/runner/io.pressure", "some avg10=12.3 avg60=0.00\n")
	oldProc, oldGroup, oldCount := procDir, groupRoot, affinityCount
	procDir, groupRoot, affinityCount = proc, groups, func() int { return 8 }
	t.Cleanup(func() { procDir, groupRoot, affinityCount = oldProc, oldGroup, oldCount })
	check := func(cores, memory uint32, total uint64, cpu uint32) {
		t.Helper()
		facts, err := ReadFacts("fixture")
		if err != nil || facts.Cores != cores || facts.MemoryBytes != total {
			t.Fatalf("Unexpected facts %+v, %v", facts, err)
		}
		load, err := ReadLoad()
		if err != nil || load.MemoryPercent != memory || load.CPUPercent != cpu || load.DiskPressurePercent == nil || *load.DiskPressurePercent != 12 {
			t.Fatalf("Unexpected load %+v, %v", load, err)
		}
	}
	check(2, 50, 4194304, 101)
	// A sibling database and a separate preview service share the tenant's disk.
	write(groups+"/tenant/io.pressure", "some avg10=31.2 avg60=0.00\n")
	write(groups+"/io.pressure", "some avg10=25.9 avg60=0.00\n")
	if load, err := ReadLoad(); err != nil || load.DiskPressurePercent == nil || *load.DiskPressurePercent != 31 {
		t.Fatalf("The runner missed disk pressure in its parent budget: %+v, %v", load, err)
	}
	write(groups+"/tenant/io.pressure", "some avg10=0.0 avg60=0.00\n")
	write(groups+"/io.pressure", "some avg10=0.0 avg60=0.00\n")
	// Both an affinity update and a tighter child budget are visible without restarting.
	affinityCount = func() int { return 1 }
	write(groups+"/tenant/runner/memory.max", "2097152")
	write(groups+"/tenant/runner/memory.current", "1887437")
	check(1, 90, 2097152, 101)
	affinityCount = func() int { return 4 }
	write(groups+"/tenant/cpu.max", "max 100000")
	write(groups+"/tenant/runner/memory.current", "0")
	check(4, 50, 2097152, 101)
	write(groups+"/tenant/runner/cpu.stat", "usage_usec 1000\n")
	check(4, 50, 2097152, 101)
	check(4, 50, 2097152, 0)
	// Some containers expose only their permitted CPU set in /proc/stat.
	// An explicit quota equal to that count still calls for local usage.
	write(proc+"/stat", "cpu 1 2 3\n"+strings.Repeat("cpu0 1 2 3\n", 4))
	write(groups+"/tenant/runner/cpu.max", "400000 100000")
	check(4, 50, 2097152, 0)
	write(groups+"/tenant/runner/cpu.max", "25000 100000")
	check(1, 50, 2097152, 101)
}

func TestContainerCPUUsage(t *testing.T) {
	var sample cpuSample
	at := time.Unix(100000, 0)
	if _, ok := sample.measure("a", at, 0, 2.5); ok {
		t.Fatal("A single sample reported a measurement.")
	}
	if got, ok := sample.measure("a", at.Add(time.Second), 1250000, 2.5); !ok || got != 50 {
		t.Fatalf("Wrong fraction of quota: %d, %v", got, ok)
	}
	if _, ok := sample.measure("b", at.Add(2*time.Second), 1750000, 2.5); ok {
		t.Fatal("Different cgroups shared a sample.")
	}
}

func TestWorkerCores(t *testing.T) {
	for _, tc := range []struct {
		permitted      int
		quota          float64
		reserved, want uint32
	}{
		{8, 4, 2, 4}, {8, 8, 2, 6}, {4, 3.5, 2, 2}, {4, 0.5, 2, 1}, {1, 1, 0, 1},
	} {
		if n := (limits{permitted: tc.permitted, cpus: tc.quota}).workerCores(tc.reserved); n != tc.want {
			t.Errorf("%+v got %d", tc, n)
		}
	}
}
