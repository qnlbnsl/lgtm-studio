package screen

import (
	"strings"
	"unicode"
)

// NormalizeDialogText applies the server's rules for a dialog's text: invalid encoding becomes the
// replacement character, every line and paragraph separator becomes a plain line break, and every
// formatting mark, the zero-width and bidirectional ones included, is removed. The keeper screens
// the text after these rules, so the server's normalizing cannot rebuild a secret that a mark
// divided. The server's normalizeDialogText mirrors this function; both are tested against the
// shared table in src/contracts/testdata/dialog-text.json (issue 1931, review round 2, finding 1).
func NormalizeDialogText(text string) string {
	text = strings.ToValidUTF8(text, "�")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\r', r == '\u0085', r == ' ', r == ' ':
			return '\n'
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
}
