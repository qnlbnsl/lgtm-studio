package runner

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Exercise the production conversation and store without depending on read sizes
// selected by a pseudo-terminal or on the program exiting after its last write.
func secondReviewConversation(t *testing.T, wire string) (*signInStoreDouble, *signInReports, linkv1.SignInOutcome) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	store := &signInStoreDouble{stored: true}
	r, reports, _ := newSignInAttemptRunner(t, "", "", store)
	c := &signInConversation{runner: r, request: terminalBegin(), attempt: &signInAttempt{input: make(chan *linkv1.SignInInput)}, master: reader, relay: signInRelay{attempt: signInAttemptID, emit: reports.emit}, readDone: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	defer c.close()
	go func() { _, _ = writer.Write([]byte(wire)); _ = writer.Close() }()
	outcome := c.run(ctx)
	return store, reports, outcome
}

func TestSecondReviewRightMarginStoresWrongToken(t *testing.T) {
	t.Parallel()
	for name, left := range map[string]string{"backspace": "\b", "cursor left": "\x1b[D"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wire := signInScriptToken + "YZ" + left + "X\r\nStore this token securely."
			store, reports, outcome := secondReviewConversation(t, wire)
			_, puts, _ := store.state()
			if outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER || len(puts) != 0 {
				t.Fatalf("a pending-wrap edit was not refused: outcome %v, puts %d", outcome, len(puts))
			}
			if strings.Contains(reports.text(t), signInScriptToken[40:]) {
				t.Fatal("credential cells reached the website")
			}
		})
	}
}

func TestSecondReviewSnapshotsPreservePrompt(t *testing.T) {
	t.Parallel()
	var scanner claudeTokenScanner
	reports := &signInReports{}
	relay := signInRelay{attempt: signInAttemptID, emit: reports.emit}
	send := func(wire string) { out, _ := scanner.push([]byte(wire), false); relay.send(t.Context(), string(out)) }
	send("Welcome to Claude Code\r\nThis will guide you through long-lived auth token setup.\r\nA Claude subscription is required to use this token with your account.\r\nOpening browser to sign in...\r\n")
	for i := 0; i < 400; i++ {
		send("\x1b[3;1H" + string("*-"[i%2]))
	}
	const address = "https://claude.example/oauth/authorize?state=fixture"
	send("\x1b[5;1HBrowser did not open?\r\n" + address + "\r\nPaste code here if prompted")
	text := reports.text(t)
	if !strings.Contains(text, address) || !strings.Contains(text, "Paste code here if prompted") {
		t.Fatal("small redraws exhausted the relay before the authorization prompt")
	}
	if relay.offset >= signInOutputLimit {
		t.Fatal("small redraws consumed the entire output allowance")
	}
}

func TestSecondReviewUnsupportedOutputStops(t *testing.T) {
	t.Parallel()
	helper := buildACPFixture(t).helper
	for name, output := range map[string]string{"wide character": "界", "insert line": "\\033[L",
		"unknown control":    "\\033[99z",
		"invalid token":      signInScriptToken[:50] + "\\r\\nStore this token securely.",
		"unknown version":    strings.Replace(signInScriptToken, "oat01", "oat02", 1) + "\\r\\nStore this token securely.",
		"pending-wrap erase": signInScriptToken + "YZ\\033[K",
		"pending-wrap save":  signInScriptToken + "YZ\\0337\\0338",
		"ambiguous display":  signInScriptToken + "\\r\\nprivate-continuation\\r\\nStore this token securely."} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bin := signInStandIn(t, "printf '"+output+"'\nIFS= read -r input\n")
			store := &signInStoreDouble{stored: true}
			r, reports, state := newSignInAttemptRunner(t, helper, bin+":/usr/bin:/bin", store)
			if r.BeginSignIn(terminalBegin(), reports.emit) != actionDone {
				t.Fatal("could not begin sign-in")
			}
			select {
			case finished := <-reports.finished:
				if finished.GetOutcome() != linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER || finished.GetErrorMessage() != "This terminal output could not be read safely. Use Paste a setup token instead." {
					t.Fatalf("unexpected refusal: %v", finished)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("capture was refused but the sign-in kept waiting for input")
			}
			_, puts, _ := store.state()
			if len(puts) != 0 {
				t.Fatal("refused capture stored a credential")
			}
			requireNoAttemptFolders(t, state)
		})
	}
}

func TestClaudeScreenEmulatorWrapProvenance(t *testing.T) {
	t.Parallel()
	for name, prefix := range map[string]string{
		"scroll at bottom":        strings.Repeat("prompt\r\n", signInTerminalRows-1),
		"tab before token":        "prompt\t",
		"cursor save and restore": "\x1b[3;10H\x1b7discarded\x1b8",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wire := prefix + signInScriptToken + "\r\nStore this token securely."
			for _, chunk := range []int{1, len(wire)} {
				var scanner claudeTokenScanner
				var captured string
				var relayed strings.Builder
				for i := 0; i < len(wire); i += chunk {
					out, token := scanner.push([]byte(wire[i:min(len(wire), i+chunk)]), false)
					relayed.Write(out)
					if token != "" {
						captured = token
					}
				}
				if captured != signInScriptToken {
					t.Fatalf("chunk %d lost the token through emulator cursor or scroll behavior", chunk)
				}
				if strings.Contains(relayed.String(), signInScriptToken[50:]) {
					t.Fatal("a continuation escaped")
				}
			}
		})
	}
}

func TestClaudeScreenRefusalNotification(t *testing.T) {
	t.Parallel()
	for name, wire := range map[string]string{
		"split wide glyph":            "界",
		"unverified erase prefix":     "\x1b[1J",
		"unverified scrollback erase": "\x1b[3J",
		"invalid rendition":           "\x1b[0\x1b[Hprivate-fragmentm",
		"cancelled hyperlink":         "\x1b]8;;label\x1b[Hprivate-fragment\a",
		"oversized control":           "\x1b[" + strings.Repeat("0", signInAddressLimit+257),
		"input limit":                 strings.Repeat("x", 16*signInOutputLimit+1),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var scanner claudeTokenScanner
			refused := scanner.failure()
			var out []byte
			if name == "split wide glyph" {
				for i := range len(wire) {
					piece, _ := scanner.push([]byte(wire[i:i+1]), false)
					out = append(out, piece...)
				}
			} else {
				out, _ = scanner.push([]byte(wire), false)
			}
			select {
			case <-refused:
			default:
				t.Fatal("refusal did not notify the conversation")
			}
			if strings.Contains(string(out), "private-fragment") {
				t.Fatal("an unsupported control leaked text")
			}
		})
	}
	t.Run("quiet resize after prefix", func(t *testing.T) {
		t.Parallel()
		var scanner claudeTokenScanner
		refused := scanner.failure()
		scanner.push([]byte(signInScriptToken[:50]), false)
		scanner.resize(43, 19)
		select {
		case <-refused:
		default:
			t.Fatal("a refused resize cannot wake the conversation")
		}
	})
	t.Run("interrupted control", func(t *testing.T) {
		t.Parallel()
		var scanner claudeTokenScanner
		refused := scanner.failure()
		scanner.push([]byte("\x1b["), true)
		select {
		case <-refused:
		default:
			t.Fatal("an interrupted control did not notify the conversation")
		}
	})
}

func TestClaudeScreenResizeClearsTheWebsite(t *testing.T) {
	t.Parallel()
	var scanner claudeTokenScanner
	before, _ := scanner.push([]byte("\x1b[5;1HOld prompt"), false)
	scanner.resize(43, 19)
	after, _ := scanner.push([]byte("New prompt"), false)
	display := cvt.NewEmulator(43, 19)
	defer display.Close()
	_, _ = display.Write(before)
	_, _ = display.Write(after)
	if strings.Contains(display.String(), "Old prompt") || !strings.Contains(display.String(), "New prompt") {
		t.Fatal("the resized website retained stale rows")
	}
}

func TestClaudeScreenMasksPreserveColumns(t *testing.T) {
	t.Parallel()
	var scanner claudeTokenScanner
	out, _ := scanner.push([]byte(strings.Repeat(".", signInTerminalColumns-1)+"s"), false)
	display := cvt.NewEmulator(signInTerminalColumns, signInTerminalRows)
	defer display.Close()
	_, _ = display.Write(out)
	if c := display.CellAt(0, 1); c != nil && strings.TrimSpace(c.Content) != "" {
		t.Fatal("a partial-prefix mask wrapped into the next prompt row")
	}
}
