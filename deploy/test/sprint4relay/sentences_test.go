package main

import (
	"errors"
	"testing"

	"connectrpc.com/connect"
)

// TestSprintFourRelayPassesTheServerSentences covers finding m6 of review s1-review-today-server.
// The relay passes on the fixed sentences that the server's link sends now, and replaces any other
// text with its own sentence.
func TestSprintFourRelayPassesTheServerSentences(t *testing.T) {
	t.Parallel()
	for _, sentence := range []string{
		"The server cannot reach its database.",
		"The server speaks revision 8 of the link.",
	} {
		if got := publicLinkError(connect.NewWireError(connect.CodeUnavailable, errors.New(sentence))); got.Message() != sentence {
			t.Errorf("The relay passed the server's sentence %q on as %q.", sentence, got.Message())
		}
	}
	private := "The upstream at a private address refused."
	if got := publicLinkError(connect.NewWireError(connect.CodeUnavailable, errors.New(private))); got.Message() != errDisconnected.Error() {
		t.Errorf("The relay passed the text %q on as %q, want its own sentence.", private, got.Message())
	}
}
