package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

func TestHarnessInstallOutputReport(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		harness string
		size    int
		want    ReportKind
	}{
		{"claude", 1, "harness_install_output"},
		{"codex", 32 << 10, "harness_install_output"},
		{"codex", 32<<10 + 1, ""},
		{"claude", 0, ""},
		{"gemini", 1, ""},
		{"antigravity", 1, "harness_install_output"},
		{"opencode", 1, "harness_install_output"},
		{"cursor", 1, "harness_install_output"},
	} {
		event := &linkv1.Event{Report: &linkv1.Event_HarnessInstallOutput{HarnessInstallOutput: &linkv1.HarnessInstallOutput{
			Harness: c.harness, Output: make([]byte, c.size),
		}}}
		if got := permittedReportKind(machines.ApprovalApproved, event); got != c.want {
			t.Errorf("An approved machine's %s report of %d bytes has kind %q, want %q.", c.harness, c.size, got, c.want)
		}
		if got := permittedReportKind(machines.ApprovalWaiting, event); got != "" {
			t.Errorf("A waiting machine's install report has kind %q.", got)
		}
	}
}
