package main

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

// The fixture pins the editor to row 3. Its answer preview must stay on row 1,
// even when a governed start_worker call makes the opening goal longer than a row.
func TestNativeScreenLongAnswerKeepsTheEditorAtItsCursor(t *testing.T) {
	t.Parallel()
	for _, cols := range []int{80, 120} {
		var output bytes.Buffer
		display := &nativeScreen{output: &output, cols: cols, rows: 24}
		display.show("answer to call start_worker " + strings.Repeat("classified work ", 30) + "\nThe project entered Define.")
		first, _, _ := strings.Cut(strings.TrimPrefix(output.String(), "\x1b[2J\x1b[H"), "\r\n")
		if utf8.RuneCountInString(first) >= cols {
			t.Fatalf("The answer preview occupies %d columns at width %d and moves the editor away from row 3.", utf8.RuneCountInString(first), cols)
		}
	}
}
