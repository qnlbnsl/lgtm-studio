package checkout

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGitFailureTextScreensCredentialsAndBoundsTheMessage(t *testing.T) {
	t.Parallel()
	report := "fatal: access to 'https://owner:secret@example.invalid/path?token=secret' failed.\n" +
		"remote: " + strings.Repeat("é", GitFailureLimit)
	message := GitFailureText(report)
	if !strings.HasPrefix(message, "fatal: access to '[remote URL]' failed. remote: ") ||
		strings.Contains(message, "secret") || len(message) > GitFailureLimit || !utf8.ValidString(message) {
		t.Fatalf("Unexpected Git diagnostic: %q.", message)
	}
}
