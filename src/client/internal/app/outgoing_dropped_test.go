package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
)

// TestOutgoingLogCountsDroppedRecords checks point 3 of issue 1703: a log record that the filter
// withholds while the sign-in file cannot be read is counted, and the first record after the
// screening recovers comes after one summary line with that count.
func TestOutgoingLogCountsDroppedRecords(t *testing.T) {
	t.Parallel()
	var unreadable atomic.Bool
	filter := link.NewCheckedOutgoingFilter(func() ([]string, error) {
		if unreadable.Load() {
			return nil, link.ErrCredentialScreening
		}
		return nil, nil
	})
	var output bytes.Buffer
	logger := newOutgoingLogger(&output, filter)

	unreadable.Store(true)
	logger.Warn("first_withheld")
	logger.With("scope", "fixture").Warn("second_withheld")
	if output.Len() != 0 {
		t.Fatal("a record was written while the screening was unavailable")
	}

	unreadable.Store(false)
	logger.Info("after_recovery")
	logger.Info("later")
	var rows []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(output.String()), "\n") {
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("a log line is not JSON: %q", line)
		}
		rows = append(rows, row)
	}
	if len(rows) != 3 {
		t.Fatalf("the log holds %d lines, want the summary and two records: %s", len(rows), output.String())
	}
	summary := rows[0]
	if summary["msg"] != "log_records_dropped" || summary["code"] != "credential_screening" || summary["count"] != float64(2) {
		t.Errorf("the first line after recovery is not the summary of two dropped records: %v", summary)
	}
	if rows[1]["msg"] != "after_recovery" || rows[2]["msg"] != "later" {
		t.Error("the records after recovery were not written in order after one summary")
	}
}
