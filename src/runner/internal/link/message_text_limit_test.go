package link

import (
	"strings"
	"testing"
)

// TestMessageCommandTextAllowsServerLine checks the second review round of issue 194. The text of a
// Prompt or a Steer may carry the server's line of a possible repeat on top of a message of full
// size, as one input, and no more. A goal keeps the limit of a message.
func TestMessageCommandTextAllowsServerLine(t *testing.T) {
	t.Parallel()
	line := "LGTM Studio sent this message before this conversation resumed, and it may be a repeat.\n"
	if !attachedMessage(line+strings.Repeat("a", commandTextLimit), nil) {
		t.Error("A message of full size with the line of a possible repeat was refused.")
	}
	if attachedMessage(strings.Repeat("a", commandTextLimit+129), nil) {
		t.Error("A message above the allowance of the server's line was accepted.")
	}
	if commandMessage(strings.Repeat("a", commandTextLimit+1)) {
		t.Error("A goal above the limit of a message was accepted.")
	}
}
