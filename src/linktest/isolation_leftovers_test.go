package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestIsolationReportsSkippedReadOnlyFolders(t *testing.T) {
	t.Parallel()
	f := newIsolationFixture(t, isolationBubblewrap(t))
	lead, _, project := f.leadOn(t, f.homeID, "isolation skipped folders goal")
	f.log.wait(t, sprintSixWait, "the lead to finish its first turn", lead, sprintFiveIdle)
	f.stopAndWait(t, lead)

	const missing = "~/isolation-missing"
	if err := os.Mkdir(filepath.Join(f.home, ".cargo"), 0o700); err != nil {
		t.Fatal("Could not create the read-only folder.")
	}
	if err := f.updateFolders(t.Context(), project, "~/.cargo", missing); err != nil {
		t.Fatalf("The read-only folders were refused: %v", err)
	}
	hold := f.holds.hold(t, lead, "agent_started")
	if _, err := f.resume(t, lead, nil); err != nil {
		t.Fatalf("The resume of the lead was refused: %v", err)
	}
	start := f.nextStart(t, lead, 1)
	number := hold.wait(t)
	buffered, _ := readSprintFiveBuffer(t, f.opts.StateDir)
	index := slices.IndexFunc(buffered, func(event sprintFiveBuffered) bool { return event.number == number })
	if index < 0 {
		t.Fatal("The start report did not remain in the buffer while the relay held it.")
	}
	report := buffered[index].event.GetAgentStarted()
	if report.GetStartId() != start || !slices.Equal(report.GetSkippedReadOnlyFolders(), []string{missing}) {
		t.Errorf("The resumed start reported skipped folders %q, want only %q.", report.GetSkippedReadOnlyFolders(), missing)
	}
	hold.open()
	f.log.wait(t, sprintSixWait, "the server to accept the resumed start report", lead, sprintFiveIdle)
}
