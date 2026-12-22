package testrun

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The cap is the runner's memory minus 2 gibibytes, or 80 percent of it when that is less
// (rule 64).
func TestMemoryCapBytes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the cap exists on Linux only")
	}
	const gib = 1 << 30
	for memory, want := range map[uint64]uint64{
		4 * gib:  2 * gib,
		8 * gib:  6 * gib,
		16 * gib: 16 * gib / 5 * 4,
		64 * gib: 64 * gib / 5 * 4,
	} {
		if got := memoryCapBytes(memory); got != want {
			t.Errorf("a runner with %d GiB gets a cap of %d bytes, want %d", memory/gib, got, want)
		}
	}
}

// An item that allocates past the cap of its part fails with "Ended at the memory cap", and the
// other items of the part pass (rules 64 to 66). The cap is set small through the test option.
func TestItemEndedAtMemoryCap(t *testing.T) {
	t.Parallel()
	env := append(testEnv(t), "XDG_RUNTIME_DIR="+envOrEmpty("XDG_RUNTIME_DIR"))
	if !memoryCapSupported(context.Background(), env) {
		t.Skip("this machine has no systemd user session that may set memory")
	}
	source := packSource(t, map[string]string{"item.sh": "#!/bin/sh\n" +
		"[ \"$1\" = hog ] && exec sh -c 'head -c 400m /dev/zero | tail > /dev/null'\nexit 0\n"})
	rec := newRecorder()
	r := newTestRunner(t, t.TempDir(), source, rec, func(o *Options) {
		o.NoMemoryCap = false
		o.MemoryCapBytes = 64 << 20
		o.StopMinimum = time.Minute
	})
	if report := r.ScanTools(context.Background()); !report.GetMemoryCap() {
		t.Fatal("the scan reported no memory cap on a runner that has one")
	}
	definition := definitionText(t, map[string]any{"key": "mem", "kind": "command",
		"command": map[string]string{"list": "printf 'hog\\nok\\n'", "run": "./item.sh {item}"}})
	cmd, _ := listCommand(source, definition, "mem")
	if got := r.Begin(cmd, 2); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	job := runListed(t, r, rec, cmd, 2)
	ended := rec.ended(t, job, time.Minute)
	if ended.GetFault() != faultNone {
		t.Fatalf("the part ended %v: %s", ended.GetFault(), ended.GetOutput())
	}
	results := rec.results(job)
	if hog := results["hog"]; hog.GetOutcome() != outcomeMemoryCap || !strings.Contains(hog.GetOutput(), memoryCapWords) {
		t.Errorf("the item past the cap ended %v: %q", hog.GetOutcome(), hog.GetOutput())
	}
	if ok := results["ok"]; ok.GetOutcome() != outcomePassed {
		t.Errorf("the other item ended %v: %q", ok.GetOutcome(), ok.GetOutput())
	}
}

// A runner whose cap is turned off reports no cap.
func TestNoMemoryCapReported(t *testing.T) {
	t.Parallel()
	r := testRunner(t, t.TempDir(), nil, newRecorder(), nil)
	if r.ScanTools(context.Background()).GetMemoryCap() {
		t.Error("a runner without a cap reported one")
	}
}

func envOrEmpty(name string) string { return os.Getenv(name) }
