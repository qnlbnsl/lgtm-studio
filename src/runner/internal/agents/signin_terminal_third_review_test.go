package agents

import (
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The website and the emulator disagree on these operations after delayed wrap.
// Neither display is a safe source for an automatically stored credential.
func TestThirdReviewMarginMatchesWebsite(t *testing.T) {
	t.Parallel()
	for name, control := range map[string]string{
		"erase to end of line":    "\x1b[K",
		"cursor save and restore": "\x1b7\x1b8",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wire := signInScriptToken + "YZ" + control + "X\r\nStore this token securely."
			store, reports, outcome := secondReviewConversation(t, wire)
			_, puts, _ := store.state()
			if outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER || len(puts) != 0 {
				t.Fatalf("ambiguous margin operation stored a credential: outcome %v, puts %d", outcome, len(puts))
			}
			if strings.Contains(reports.text(t), signInScriptToken[40:]) {
				t.Fatal("credential cells reached the website")
			}
		})
	}
}

func TestClaudeScreenPendingWrapRefusesControls(t *testing.T) {
	t.Parallel()
	controls := map[string]string{
		"save": "\x1b7", "restore": "\x1b8", "cursor": "\x1b[D",
		"erase line": "\x1b[K", "erase screen": "\x1b[2J",
		"save position": "\x1b[s", "restore position": "\x1b[u", "margins": "\x1b[r",
		"mode":         "\x1b[?25h",
		"device query": "\x1b[c", "version query": "\x1b[>0q", "keyboard query": "\x1b[?u",
	}
	for b := byte(0); b < 32; b++ {
		if b != '\r' && b != '\n' {
			controls[fmt.Sprintf("control %02x", b)] = string([]byte{b})
		}
	}
	controls["delete"] = "\x7f"
	for _, columns := range []int{10, 80, 500} {
		first := signInScriptToken[:min(columns, len(signInScriptToken))]
		for row, prefix := range map[string]string{
			"public row":              strings.Repeat(".", columns),
			"credential first row":    strings.Repeat(".", columns-len(first)) + first,
			"credential continuation": signInScriptToken + strings.Repeat("x", 2*columns-len(signInScriptToken)%columns),
		} {
			for name, control := range controls {
				t.Run(fmt.Sprintf("%d/%s/%s", columns, row, name), func(t *testing.T) {
					t.Parallel()
					for _, split := range []bool{false, true} {
						if split && len(control) == 1 {
							continue
						}
						var scanner claudeTokenScanner
						scanner.resize(columns, 24)
						defer scanner.close()
						scanner.push([]byte(prefix), false)
						if scanner.discard {
							t.Fatal("printing at the margin was refused")
						}
						first, rest := control, ""
						if split {
							first, rest = control[:1], control[1:]
						}
						// A lone escape byte waits, because a color change may follow; the
						// control refuses as soon as its final byte arrives.
						out, token := scanner.push([]byte(first), false)
						if first == "\x1b" {
							if len(out) != 0 || token != "" {
								t.Fatal("a pending escape published output or a credential")
							}
							next := rest
							if next == "" {
								next = "X" // a bare escape refuses with the byte after it
							}
							out, token = scanner.push([]byte(next), false)
							rest = ""
						}
						select {
						case <-scanner.failure():
						default:
							t.Fatalf("split %v: a margin control did not immediately refuse capture", split)
						}
						if len(out) != 0 || token != "" {
							t.Fatal("a refused control published output or a credential")
						}
						out, token = scanner.push([]byte(rest+"X\r\nStore this token securely."), true)
						if len(out) != 0 || token != "" {
							t.Fatal("output escaped after refusal")
						}
					}
				})
			}
		}
	}
}

func TestClaudeScreenPendingWrapAllowsTextAndLineBreaks(t *testing.T) {
	t.Parallel()
	for name, continuation := range map[string]string{
		"print": "X\r\n", "carriage return": "\r\n", "line feed": "\n",
		"rendition after print":           "X\x1b[0m\r\n",
		"rendition after carriage return": "\r\x1b[0m\n",
		"rendition after line feed":       "\n\x1b[0m",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wire := signInScriptToken + "YZ" + continuation + "Store this token securely."
			for _, chunk := range []int{1, len(wire)} {
				var scanner claudeTokenScanner
				defer scanner.close()
				var got string
				for i := 0; i < len(wire); i += chunk {
					_, token := scanner.push([]byte(wire[i:min(i+chunk, len(wire))]), false)
					if token != "" {
						got = token
					}
				}
				want := signInScriptToken + "YZ"
				if strings.HasPrefix(continuation, "X") {
					want += "X"
				}
				if scanner.discard || got != want {
					t.Fatalf("chunk %d: ordinary margin continuation lost the token", chunk)
				}
			}
		})
	}
	t.Run("cursor at margin without pending wrap", func(t *testing.T) {
		t.Parallel()
		var scanner claudeTokenScanner
		defer scanner.close()
		wire := strings.Repeat(" ", 79) + "\x1b[0m\r" + signInScriptToken + "\r\nStore this token securely."
		if _, token := scanner.push([]byte(wire), false); scanner.discard || token != signInScriptToken {
			t.Fatal("merely reaching the last column refused capture")
		}
	})
}

// A colored token whose last character lands in the last column is ordinary
// Claude Code output at some window widths. Color changes and hyperlink ends
// move no cursor in any terminal, so they must not refuse the sign-in.
func TestClaudeScreenPendingWrapAllowsColorAndHyperlinkEnds(t *testing.T) {
	t.Parallel()
	pad := strings.Repeat(" ", 80-len(signInScriptToken))
	for name, end := range map[string]string{
		"color reset":    "\x1b[39m",
		"full reset":     "\x1b[0m",
		"hyperlink end":  "\x1b]8;;\a",
		"color then end": "\x1b[0m\x1b]8;;\a",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wire := pad + "\x1b[32m" + signInScriptToken + end + "\r\nStore this token securely."
			store, reports, outcome := secondReviewConversation(t, wire)
			_, puts, _ := store.state()
			if outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN || len(puts) != 1 || puts[0].GetClaudeToken() != signInScriptToken {
				t.Fatalf("a colored token ending at the margin was not stored: outcome %v, puts %d", outcome, len(puts))
			}
			if strings.Contains(reports.text(t), signInScriptToken[40:]) {
				t.Fatal("credential cells reached the website")
			}
		})
	}
}
