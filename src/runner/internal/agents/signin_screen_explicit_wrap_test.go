package agents

import (
	"strconv"
	"strings"
	"testing"
)

func capturedClaudeToken() string {
	const repeated = "Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z_-"
	const ending = "Ab3dEf6hIj9kLm2nOp5qRs8tUv1AA"
	return claudeTerminalTokenPrefix + strings.Repeat(repeated, 2) + ending
}

// capturedClaudeTokenScreen reproduces the token rows and cursor movements in
// the two Claude Code 2.1.322 captures without committing either capture or a
// complete token literal.
func capturedClaudeTokenScreen(columns int, token string) string {
	first := token[:columns-1]
	rest := token[columns-1:]
	start := "\x1b[HYour OAuth token (valid for 1 year):\x1b[K\r\x1b[1B\x1b[K\r\x1b[1B \x1b[38;2;255;193;7m" + first
	switch columns {
	case 100:
		return start + "\r\x1b[1C\x1b[1B" + rest +
			"\r\x1b[1C\x1b[1B\x1b[39m\x1b[K\r\x1b[1C\x1b[1B\x1b[38;2;153;153;153mStore this token securely."
	case 80:
		return start + "\r\x1b[1B\x1b[39m \x1b[38;2;255;193;7m" + rest +
			"\r\x1b[1C\x1b[2B\x1b[38;2;153;153;153mStore this\x1b[13Gtoken securely."
	default:
		panic("unsupported captured width")
	}
}

func pushClaudeScreenBytewise(scanner *claudeTokenScanner, wire string) (string, []string) {
	var relayed strings.Builder
	var tokens []string
	for i := range len(wire) {
		out, token := scanner.push([]byte(wire[i:i+1]), false)
		relayed.Write(out)
		if token != "" {
			tokens = append(tokens, token)
		}
	}
	return relayed.String(), tokens
}

func TestClaudeScreenReadsCapturedExplicitTokenWraps(t *testing.T) {
	t.Parallel()
	token := capturedClaudeToken()
	for _, size := range []struct {
		name          string
		columns, rows int
	}{{"100x30", 100, 30}, {"80x24", 80, 24}} {
		t.Run(size.name, func(t *testing.T) {
			t.Parallel()
			var scanner claudeTokenScanner
			scanner.resize(size.columns, size.rows)
			relayed, tokens := pushClaudeScreenBytewise(&scanner, capturedClaudeTokenScreen(size.columns, token))
			if scanner.discard || len(tokens) != 1 || tokens[0] != token {
				t.Fatalf("captured %d tokens with refusal %q, want the one complete token", len(tokens), scanner.refusalRule())
			}
			for i := 0; i+8 <= len(token); i++ {
				if strings.Contains(relayed, token[i:i+8]) {
					t.Fatalf("token bytes %d through %d reached the website", i, i+8)
				}
			}
		})
	}
}

func explicitTokenRows(columns, startColumn int, token string) string {
	var wire strings.Builder
	wire.WriteString("\x1b[H")
	wire.WriteString(strings.Repeat(" ", startColumn))
	width := columns - startColumn
	for len(token) > width {
		wire.WriteString(token[:width])
		token = token[width:]
		wire.WriteString("\r\x1b[")
		wire.WriteString(strconv.Itoa(startColumn))
		wire.WriteString("C\x1b[1B")
	}
	wire.WriteString(token)
	wire.WriteString("\r\x1b[")
	wire.WriteString(strconv.Itoa(startColumn))
	wire.WriteString("C\x1b[1BStore this token securely.")
	return wire.String()
}

func TestClaudeScreenExplicitTokenWrapRequiresOnlyTokenTextAtTheSameColumn(t *testing.T) {
	t.Parallel()
	const columns = 80
	token := capturedClaudeToken()
	first, rest := token[:columns-1], token[columns-1:]
	for name, wire := range map[string]string{
		"other text":       " " + first + "\r\x1b[1C\x1b[1B" + rest + " other\r\x1b[1C\x1b[1BStore this token securely.",
		"different column": " " + first + "\r\x1b[2C\x1b[1B" + rest + "\r\x1b[1C\x1b[1BStore this token securely.",
		"older row":        "\x1b[2;2H" + rest + "\x1b[1;1H " + first + "\r\x1b[3;2HStore this token securely.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var scanner claudeTokenScanner
			scanner.resize(columns, 24)
			out, stored := scanner.push([]byte(wire), true)
			if stored != "" || len(out) != 0 || scanner.refusalRule() != "credential-shape" {
				t.Fatalf("stored %d bytes, published %d bytes, refusal %q", len(stored), len(out), scanner.refusalRule())
			}
		})
	}
}

func TestClaudeScreenExplicitTokenWrapJoinsThreeRowsWithinTheLimit(t *testing.T) {
	t.Parallel()
	const columns = 80
	token := claudeTerminalTokenPrefix + strings.Repeat("Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z_-", 5)
	var scanner claudeTokenScanner
	scanner.resize(columns, 24)
	_, stored := scanner.push([]byte(explicitTokenRows(columns, 1, token)), false)
	if scanner.discard || stored != token {
		t.Fatalf("stored %d bytes with refusal %q, want %d bytes", len(stored), scanner.refusalRule(), len(token))
	}
}

func TestClaudeScreenExplicitTokenWrapRefusesMoreThanTheLimit(t *testing.T) {
	t.Parallel()
	const columns = 80
	t.Run("at limit", func(t *testing.T) {
		t.Parallel()
		token := claudeTerminalTokenPrefix + strings.Repeat("x", claudeTokenLimit-len(claudeTerminalTokenPrefix))
		var scanner claudeTokenScanner
		scanner.resize(columns, 80)
		_, stored := scanner.push([]byte(explicitTokenRows(columns, 1, token)), false)
		if scanner.discard || stored != token {
			t.Fatalf("stored %d bytes with refusal %q, want %d bytes", len(stored), scanner.refusalRule(), len(token))
		}
	})
	t.Run("over limit", func(t *testing.T) {
		t.Parallel()
		token := claudeTerminalTokenPrefix + strings.Repeat("x", claudeTokenLimit+1-len(claudeTerminalTokenPrefix))
		var scanner claudeTokenScanner
		scanner.resize(columns, 80)
		out, stored := scanner.push([]byte(explicitTokenRows(columns, 1, token)), true)
		if stored != "" || len(out) != 0 || scanner.refusalRule() != "credential-shape" {
			t.Fatalf("stored %d bytes, published %d bytes, refusal %q", len(stored), len(out), scanner.refusalRule())
		}
	})
}

// A wrapped token keeps the setup-token prefix that a single-row token needs (round 3 review).
func TestClaudeScreenExplicitTokenWrapRequiresTheSetupTokenPrefix(t *testing.T) {
	t.Parallel()
	const columns = 80
	token := claudeTokenPrefix + "unknown-" + strings.Repeat("Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z_-", 3)
	var scanner claudeTokenScanner
	scanner.resize(columns, 24)
	out, stored := scanner.push([]byte(explicitTokenRows(columns, 1, token)), true)
	if stored != "" || len(out) != 0 || scanner.refusalRule() != "credential-shape" {
		t.Fatalf("stored %d bytes, published %d bytes, refusal %q", len(stored), len(out), scanner.refusalRule())
	}
}
