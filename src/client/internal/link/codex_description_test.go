package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestCodexDescriptionMode checks that the outgoing filter keeps a signed-in description only when it
// offers the mode of the level "Automatic review" on its own harness: auto on Claude Code, and agent
// on the Codex adapter, which offers no mode auto.
func TestCodexDescriptionMode(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		harness, mode string
		kept          bool
	}{
		{"claude", "auto", true},
		{"claude", "agent", false},
		{"codex", "agent", true},
		{"codex", "auto", false},
		{"codex", "read-only", false},
	} {
		described := &linkv1.HarnessDescribed{
			CommandId: "018f0bab-b00f-7a1c-8abc-000000000011", Harness: test.harness,
			Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
				AdapterVersion: "1.0", SignedIn: true,
				Modes: []*linkv1.HarnessOption{{Id: test.mode, Label: "Mode"}},
			}},
		}
		NewOutgoingFilter().screenDescription(described)
		if kept := described.GetDescription() != nil; kept != test.kept {
			t.Fatalf("The filter kept a signed-in description of %s with the mode %s: %v, want %v.", test.harness, test.mode, kept, test.kept)
		}
	}
}
