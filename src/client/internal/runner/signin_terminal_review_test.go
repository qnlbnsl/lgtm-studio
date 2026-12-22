package runner

import (
	"strings"
	"testing"
)

func reviewRedraw(t *testing.T, split bool) {
	t.Helper()
	var scanner claudeTokenScanner
	const columns = 45
	// A real soft wrap leaves the credential on two screen rows.
	wire := "\x1b[H" + strings.Repeat(" ", 80-columns) + signInScriptToken + "\r\nStore this token securely.\r\n"
	out, token := scanner.push([]byte(wire), false)
	if token != signInScriptToken {
		t.Fatal("the rendered token was not captured whole")
	}
	relayed := string(out)
	redraw := "\x1b[2;1H" + signInScriptToken[columns:]
	if split {
		for i := range len(redraw) {
			out, _ = scanner.push([]byte(redraw[i:i+1]), false)
			relayed += string(out)
		}
	} else {
		out, _ = scanner.push([]byte(redraw), false)
		relayed += string(out)
	}
	if strings.Contains(relayed, signInScriptToken[columns:]) {
		t.Fatal("a continuation repaint escaped masking")
	}
}

func TestReviewPartialRedraw(t *testing.T) {
	t.Parallel()
	reviewRedraw(t, false)
}
func TestReviewSplitPartialRedraw(t *testing.T) {
	t.Parallel()
	reviewRedraw(t, true)
}

func TestReviewOverwrittenTokenAndCopiedLabel(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string]string{
		"overwrite": signInScriptToken[:50] + "\r\x1b[2K" + signInScriptToken + "\r\nStore this token securely.",
		"Copied":    signInScriptToken + "\r\nCopied\r\nStore this token securely.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var scanner claudeTokenScanner
			_, token := scanner.push([]byte(wire), true)
			if token != signInScriptToken {
				t.Fatalf("stored %d bytes, want %d", len(token), len(signInScriptToken))
			}
		})
	}
}

func TestReviewInterruptedPlainDisplay(t *testing.T) {
	t.Parallel()
	var scanner claudeTokenScanner
	out, token := scanner.push([]byte("\x1b[32m"+signInScriptToken[:50]+"\r\n"), true)
	if token != "" || strings.Contains(string(out), signInScriptToken[:50]) {
		t.Fatal("an interrupted first row was stored or exposed")
	}
}

func TestClaudeScreenRefusesUnprovableCredentials(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string]string{
		"no completion":         signInScriptToken,
		"invalid character":     signInScriptToken + "+invalid\r\nStore this token securely.",
		"unknown version":       strings.Replace(signInScriptToken, "oat01", "oat02", 1) + "\r\nStore this token securely.",
		"hard-wrapped suffix":   signInScriptToken + "\r\nprivate-continuation\r\nStore this token securely.",
		"two credentials":       signInScriptToken + "\r\n" + signInScriptToken + "\r\nStore this token securely.",
		"unsupported insertion": signInScriptToken + "\x1b[L\r\nStore this token securely.",
		"wide glyph":            "界" + signInScriptToken + "\r\nStore this token securely.",
		"erased prefix":         signInScriptToken[:50] + "\r\x1b[2K" + signInScriptToken[50:] + "\r\nStore this token securely.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var s claudeTokenScanner
			out, token := s.push([]byte(wire), true)
			if token != "" {
				t.Fatal("an unprovable token was accepted")
			}
			if strings.Contains(string(out), signInScriptToken[50:]) {
				t.Fatal("private cells escaped")
			}
			if strings.Contains(string(out), "private-continuation") {
				t.Fatal("an unrecognized continuation escaped")
			}
		})
	}
}

func TestClaudeScreenNeverRelaysLaterCredentialCopies(t *testing.T) {
	t.Parallel()
	var s claudeTokenScanner
	_, token := s.push([]byte(signInScriptToken+"\r\nStore this token securely."), false)
	if token != signInScriptToken {
		t.Fatal("the completed screen was not captured")
	}
	out, _ := s.push([]byte("\x1b[10;1H"+signInScriptToken[45:]), true)
	if len(out) != 0 {
		t.Fatal("a credential copy after completion was relayed")
	}
	// The same copy can be in the read that first contains completion, either
	// above or below the original credential. Cell painting order must mask it.
	for _, row := range []string{"1", "10"} {
		var sameRead claudeTokenScanner
		wire := "prompt\r\n" + signInScriptToken + "\r\nStore this token securely." + "\x1b[" + row + ";1H" + signInScriptToken[45:]
		out, token := sameRead.push([]byte(wire), true)
		if token != signInScriptToken || strings.Contains(string(out), signInScriptToken[45:]) {
			t.Fatal("a same-read copy into unrelated cells escaped masking")
		}
	}
}

func TestClaudeScreenRedrawAndResize(t *testing.T) {
	t.Parallel()
	var s claudeTokenScanner
	wire := strings.Repeat(" ", 35) + signInScriptToken + "\r\nStore this token securely."
	// The prefix is erased in the same read in which it was first displayed.
	out, token := s.push([]byte(wire+"\x1b[1;1H\x1b[2K\x1b[2;1H"+signInScriptToken[45:]), false)
	if token != "" || strings.Contains(string(out), signInScriptToken[45:]) {
		t.Fatal("a same-read repaint exposed cells or stored an erased token")
	}
	s.resize(43, 19)
	if _, token := s.push([]byte(signInScriptToken+"\r\nStore this token securely."), true); token != "" || !s.discard {
		t.Fatal("a resize guessed the credential layout")
	}
}
