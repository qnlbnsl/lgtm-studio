package linktest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A failed assertion can overlap a memory kill on the same runner. Only the killed test should
// receive the memory outcome, which must also reach the notice to the agent.
func TestTestingClientSeparatesMemoryKillFromOrdinaryFailure(t *testing.T) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtime.GOOS != "linux" || runtime.NumCPU() < 2 || runtimeDir == "" ||
		exec.Command("systemctl", "--user", "show-environment").Run() != nil {
		t.Skip("The check needs a Linux systemd user session and two test slots.")
	}
	f := newTestingFixture(t)
	capped := f.startRunner(t, "Capped machine", testingRunnerOptions{uv: "0.0.17", env: map[string]string{
		"XDG_RUNTIME_DIR":                   runtimeDir,
		"LGTM_CLIENT_TEST_MEMORY_CAP_BYTES": strconv.Itoa(64 << 20),
	}})
	setTestingPoolSlots(t, f, capped, 2)
	f.row(t, capped.id, "the memory cap to reach the machine page", func(c *webv1.Client) bool { return c.GetTestMemoryCap() })
	definition := f.commitSuites(t, f.suiteOf("memory", map[string][]testingStep{
		"hog":       {{Wait: "assertion.json"}, {Print: "about to allocate"}, {AllocateMiB: 400}},
		"assertion": {{Wait: "release-assertion"}, {Fail: "a real assertion failed"}},
	}, map[string]any{"needs": map[string]any{"tools": []string{"uv>=0.0.17"}}}))
	agent, start, _ := f.lead(t, "memory cap and another failure", append(testingPropose(), testingRun("check", nil)))
	f.approveFirst(t, start, definition)
	runID := f.runID(t, start, "check")
	report := f.report(t, "assertion", func(item testingReport) bool { return item.PID > 0 })
	group, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", report.PID))
	if err != nil {
		t.Fatal(err)
	}
	control, found := strings.CutPrefix(strings.TrimSpace(string(group)), "0::")
	slice, scope, inside := strings.Cut(control, "/lgtm-tests.slice/")
	if !found || !inside || !strings.HasSuffix(scope, ".scope") {
		t.Fatalf("The test process ran in control group %q.", group)
	}
	for name, want := range map[string]string{"memory.max": strconv.Itoa(64 << 20), "memory.swap.max": "0"} {
		got, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", slice, "lgtm-tests.slice", name))
		if err != nil || strings.TrimSpace(string(got)) != want {
			t.Errorf("The test slice's %s is %q, want %s. %v", name, got, want, err)
		}
	}
	if value, found := report.variable("DBUS_SESSION_BUS_ADDRESS"); found {
		t.Errorf("The test process received the session bus address %q.", value)
	}
	waitFor(t, testingWait, "the memory result before releasing the other item", func() bool {
		return testingResult(f.getRun(t, runID).GetFailed(), "memory", "hog") != nil
	})
	f.releaseItem(t, "release-assertion")
	ended := f.ended(t, runID)
	requireRunState(t, ended, webv1.TestRunState_TEST_RUN_STATE_FAILED)
	hog := testingResult(ended.GetFailed(), "memory", "hog")
	if hog.GetOutcome() != webv1.TestResultOutcome_TEST_RESULT_OUTCOME_MEMORY_CAP ||
		!strings.Contains(hog.GetOutput(), "about to allocate") ||
		!strings.Contains(hog.GetOutput(), "Ended at the memory cap") {
		t.Errorf("The killed item returned %v.", hog)
	}
	assertion := testingResult(ended.GetFailed(), "memory", "assertion")
	if assertion.GetOutcome() != webv1.TestResultOutcome_TEST_RESULT_OUTCOME_FAILED ||
		!strings.Contains(assertion.GetOutput(), "a real assertion failed") {
		t.Errorf("The ordinary failure returned %v.", assertion)
	}
	notice := f.notice(t, agent, runID)
	wallTime := fmt.Sprintf("Wall time %d ms.", ended.GetRun().GetWallMilliseconds())
	if !strings.Contains(notice, wallTime) || strings.Count(notice, "Ended at the memory cap") != 1 {
		t.Errorf("The notice should include %q and exactly one memory-cap reason. Got %q.", wallTime, notice)
	}
}
