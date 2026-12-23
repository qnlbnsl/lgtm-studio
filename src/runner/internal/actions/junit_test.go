package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCountsReadJUnitReports checks the rule "Test counts come from JUnit reports": passed, failed
// and skipped test cases, each failure with its name, file and message within their limits, each file
// counted once, and the budget of 20 MiB.
func TestCountsReadJUnitReports(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	write := func(name, text string) {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	counts := NewCounts(folder)
	counts.Gather()
	if counts.Tests() != nil {
		t.Fatalf("counts without a report = %v, want none", counts.Tests())
	}
	write("unit.xml", `<testsuites><testsuite><testcase classname="pkg" name="A"/><testcase name="B"><skipped/></testcase>`+
		`<testcase classname="pkg" name="C"><failure message="want 1">trace</failure></testcase></testsuite></testsuites>`)
	counts.Gather()
	write("deep/more.xml", `<testsuite><testcase name="D" file="d_test.go"><error>`+strings.Repeat("é", 800)+`</error></testcase></testsuite>`)
	write("notes.txt", `<testcase name="E"/>`)
	counts.Gather()
	counts.Gather()
	tests := counts.Tests()
	if tests.GetPassed() != 1 || tests.GetSkipped() != 1 || tests.GetFailed() != 2 {
		t.Fatalf("counts = %v, want 1 passed, 1 skipped, 2 failed", tests)
	}
	first, second := tests.GetFailures()[0], tests.GetFailures()[1]
	if first.GetName() != "pkg.C" || first.GetFile() != "unit.xml" || first.GetMessage() != "want 1" {
		t.Errorf("first failure = %v", first)
	}
	if second.GetName() != "D" || second.GetFile() != "d_test.go" || len(second.GetMessage()) > maxFailureMessage || !strings.HasPrefix(second.GetMessage(), "é") {
		t.Errorf("second failure = %q, %q, %d bytes", second.GetName(), second.GetFile(), len(second.GetMessage()))
	}
	// A report above the budget is not read.
	big := NewCounts(t.TempDir())
	big.read = maxReportBytes - 10
	if err := os.WriteFile(filepath.Join(big.folder, "big.xml"), []byte(`<testcase name="X"/><testcase name="Y"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	big.Gather()
	if big.Tests() != nil {
		t.Errorf("a report above the budget was counted: %v", big.Tests())
	}
}

// TestCountsKeepFiftyFailures checks that a run keeps at most 50 failed tests.
func TestCountsKeepFiftyFailures(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	var text strings.Builder
	text.WriteString("<testsuite>")
	for range 60 {
		text.WriteString(`<testcase name="T"><failure/></testcase>`)
	}
	text.WriteString("</testsuite>")
	if err := os.WriteFile(filepath.Join(folder, "r.xml"), []byte(text.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	counts := NewCounts(folder)
	counts.Gather()
	if tests := counts.Tests(); tests.GetFailed() != 60 || len(tests.GetFailures()) != maxFailures {
		t.Errorf("failed %d with %d failures, want 60 with %d", tests.GetFailed(), len(tests.GetFailures()), maxFailures)
	}
}
