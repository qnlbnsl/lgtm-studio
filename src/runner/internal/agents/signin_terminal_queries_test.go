package agents

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Claude Code 2.1.322 asks the terminal for its version (XTVERSION), its keyboard
// protocol flags and an application query (OSC 7501), then draws welcome art with
// single-width block elements. Neither may stop the sign-in screen.
func TestClaudeScreenAcceptsVersion2_1_322Startup(t *testing.T) {
	t.Parallel()
	queries := "\x1b[>0q\x1b[?u\x1b]7501;?\a\x1b[?1004h\x1b[?2004h\x1b[?2031h\x1b[c"
	for name, wire := range map[string]string{
		"before the token": queries + "\x1b[32m" + signInScriptToken + "\x1b[39m\r\nStore this token securely.",
		// Claude Code 2.1.322 draws its welcome art with block elements before the link.
		"welcome art": "Welcome to Claude Code\r\n\x1b[6G*\x1b[46G\u2588\u2588\u2593\u2591\r\n\x1b[13G\u2591\u2584\u2588\r\n" + signInScriptToken + "\r\nStore this token securely.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store, reports, outcome := secondReviewConversation(t, wire)
			_, puts, _ := store.state()
			if outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN || len(puts) != 1 || puts[0].GetClaudeToken() != signInScriptToken {
				t.Fatalf("terminal queries stopped the sign-in: outcome %v, puts %d", outcome, len(puts))
			}
			if strings.Contains(reports.text(t), signInScriptToken[40:]) {
				t.Fatal("credential cells reached the website")
			}
		})
	}
}

// A sequence that can change the screen and that the emulator does not know is still refused.
func TestClaudeScreenStillRefusesUnknownScreenSequences(t *testing.T) {
	t.Parallel()
	store, _, outcome := secondReviewConversation(t, "\x1b[5;7$x"+signInScriptToken+"\r\nStore this token securely.")
	_, puts, _ := store.state()
	if outcome == linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN || len(puts) != 0 {
		t.Fatalf("an unknown screen sequence was accepted: outcome %v, puts %d", outcome, len(puts))
	}
}
