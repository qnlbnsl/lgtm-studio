package runner

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Claude Code 2.1.322 resets the character set when it shows "Paste code here if
// prompted >": ESC ( B selects US ASCII for G0, and Shift In selects G0. Both leave
// every cell as it was, so the sign-in must keep reading.
func TestClaudeScreenAcceptsPastePromptCharsetReset(t *testing.T) {
	t.Parallel()
	wire := "Paste code here if prompted >\r\r\n\x1b[>0q\x1b[?u\x1b]7501;?\a\x1b[c\x1b(B\x0f\x1b[?2004h\r\x1b[31C\x1b[1A" +
		"\r\n" + signInScriptToken + "\r\nStore this token securely."
	store, reports, outcome := secondReviewConversation(t, wire)
	_, puts, _ := store.state()
	if outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN || len(puts) != 1 || puts[0].GetClaudeToken() != signInScriptToken {
		t.Fatalf("the paste prompt stopped the sign-in: outcome %v, puts %d", outcome, len(puts))
	}
	if strings.Contains(reports.text(t), signInScriptToken[40:]) {
		t.Fatal("credential cells reached the website")
	}
}

// The line-drawing set and Shift Out would change how later bytes are drawn.
func TestClaudeScreenRefusesOtherCharacterSets(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string]string{
		"line drawing": "\x1b(0",
		"shift out":    "\x0e",
		"G1 select":    "\x1b)0",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store, _, outcome := secondReviewConversation(t, wire+signInScriptToken+"\r\nStore this token securely.")
			_, puts, _ := store.state()
			if outcome == linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN || len(puts) != 0 {
				t.Fatalf("%s was accepted", name)
			}
		})
	}
}
