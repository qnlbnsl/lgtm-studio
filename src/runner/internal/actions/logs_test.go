package actions

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const testRunID = "0b1c2d3e-4f50-4617-8899-aabbccddeeff"

// TestReadLogReadsPartsOfAStep checks the rule "Logs stay on the machine": a log is read in parts of
// at most 262,144 bytes, also while it grows, and a run without logs is gone.
func TestReadLogReadsPartsOfAStep(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plan := []*linkv1.ActionJobPlan{{Id: "a", Name: "a", Steps: []string{"one", "two"}}}
	logs, err := openLogs(root, testRunID, plan)
	if err != nil {
		t.Fatal(err)
	}
	defer logs.close()
	empty, err := ReadLog(root, &linkv1.ReadActionLog{RunId: testRunID, Job: 0, Step: 1})
	if err != nil || empty.Info.GetSize() != 0 || len(empty.Data) != 0 {
		t.Fatalf("a step without output = %v, %v; want an empty log", empty, err)
	}
	logs.write(0, 1, []byte("first\n"))
	logs.write(0, 1, []byte(strings.Repeat("x", MaxLogRead+10)))
	part, err := ReadLog(root, &linkv1.ReadActionLog{RunId: testRunID, Job: 0, Step: 1, Offset: 6, Length: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	if part.Info.GetSize() != uint64(6+MaxLogRead+10) || len(part.Data) != MaxLogRead || part.Info.GetKind() != linkv1.FileKind_FILE_KIND_TEXT {
		t.Errorf("part = size %d, %d bytes, kind %v", part.Info.GetSize(), len(part.Data), part.Info.GetKind())
	}
	tail, err := ReadLog(root, &linkv1.ReadActionLog{RunId: testRunID, Job: 0, Step: 1, Offset: 0, Length: 6})
	if err != nil || string(tail.Data) != "first\n" {
		t.Errorf("first part = %q, %v", tail.Data, err)
	}
	var refusal *LogError
	if _, err := ReadLog(root, &linkv1.ReadActionLog{RunId: "1b1c2d3e-4f50-4617-8899-aabbccddeeff"}); !errors.As(err, &refusal) ||
		refusal.Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Errorf("an unknown run = %v, want NOT_FOUND", err)
	}
	if _, err := ReadLog(root, &linkv1.ReadActionLog{RunId: "../x"}); !errors.As(err, &refusal) ||
		refusal.Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER {
		t.Errorf("an invalid run = %v, want a refusal", err)
	}
}

// TestSweepLogsKeepsSevenDays checks that the logs of a run go 7 days after their last change.
func TestSweepLogsKeepsSevenDays(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	now := time.Now()
	old, fresh := "1b1c2d3e-4f50-4617-8899-aabbccddeeff", "2b1c2d3e-4f50-4617-8899-aabbccddeeff"
	for _, id := range []string{old, fresh} {
		if err := os.MkdirAll(filepath.Join(root, id), 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, id, "0-0.log")
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	eightDays := now.Add(-8 * 24 * time.Hour)
	sixDays := now.Add(-6 * 24 * time.Hour)
	for path, when := range map[string]time.Time{
		filepath.Join(root, old, "0-0.log"): eightDays, filepath.Join(root, old): eightDays,
		filepath.Join(root, fresh, "0-0.log"): sixDays, filepath.Join(root, fresh): eightDays,
	} {
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	if err := SweepLogs(root, now); err != nil {
		t.Fatal(err)
	}
	if fileExists(filepath.Join(root, old)) {
		t.Errorf("the logs of eight days ago stay")
	}
	if !fileExists(filepath.Join(root, fresh, "0-0.log")) {
		t.Errorf("a log of six days ago was removed")
	}
}
