// Package screening matches secrets without owning product state.
package screening

import (
	"iter"
	"strings"
)

// The matcher of secrets is shared by the link's filter, the keeper's filter and the keeper's
// second screening, so that the three agree on what a secret is.

// secretEscapes lists the other spellings of the three characters of base64 that JSON and percent
// encoding escape. A text that writes a secret with any mix of them still spells the secret
// (issue 1212).
func secretEscapes(c byte) []string {
	switch c {
	case '/':
		return []string{`\/`, "%2F", "%2f"}
	case '+':
		return []string{"%2B", "%2b"}
	case '=':
		return []string{"%3D", "%3d"}
	}
	return nil
}

// secretEscapeStarts holds the first byte of every escape in secretEscapes.
const secretEscapeStarts = `\%`

// matchSpelling reports how many bytes at the front of text spell secret, with each slash, plus
// and equals sign written as itself or escaped. The next byte of text decides each escape, so the
// match never backtracks. A zero size with partial says that text ends inside a spelling, so more
// text can still complete it.
func matchSpelling(text, secret string) (size int, partial bool) {
	j := 0
	for i := 0; i < len(secret); i++ {
		if j == len(text) {
			return 0, true
		}
		c := secret[i]
		if text[j] == c {
			j++
			continue
		}
		matched := false
		for _, escape := range secretEscapes(c) {
			rest := text[j:]
			if strings.HasPrefix(rest, escape) {
				j += len(escape)
				matched = true
				break
			}
			if len(rest) < len(escape) && strings.HasPrefix(escape, rest) {
				return 0, true
			}
		}
		if !matched {
			return 0, false
		}
	}
	return j, false
}

// longestSpelling reports the longest spelling of a secret at the front of text. Without final, a
// text that ends inside a spelling is held.
func longestSpelling(text string, secrets iter.Seq[string], final bool) (size int, hold bool) {
	for secret := range secrets {
		n, partial := matchSpelling(text, secret)
		if partial {
			if !final {
				return 0, true
			}
			continue
		}
		size = max(size, n)
	}
	return size, false
}

// SecretSpan reports how many bytes at the front of text one mask covers. It is zero when no
// secret is spelled at the front. Otherwise the span reaches the end of every spelling that begins
// at its front or inside it, so a secret that overlaps another is covered whole (issue 1697). Hold
// says that more text can still start or extend the span; a final text holds nothing.
func SecretSpan(text string, secrets iter.Seq[string], final bool) (end int, hold bool) {
	end, hold = longestSpelling(text, secrets, final)
	if hold {
		return 0, true
	}
	for q := 1; q < end; q++ {
		size, partial := longestSpelling(text[q:], secrets, final)
		if partial {
			return 0, true
		}
		end = max(end, q+size)
	}
	return end, false
}

// ContainsSpelling reports whether text spells any of the secrets anywhere.
func ContainsSpelling(text string, secrets iter.Seq[string]) bool {
	for secret := range secrets {
		if secret == "" {
			continue
		}
		if strings.Contains(text, secret) {
			return true
		}
		if !strings.ContainsAny(secret, "/+=") {
			continue
		}
		for q := 0; q < len(text); q++ {
			if c := text[q]; c != secret[0] && strings.IndexByte(secretEscapeStarts, c) < 0 {
				continue
			}
			if n, _ := matchSpelling(text[q:], secret); n > 0 {
				return true
			}
		}
	}
	return false
}
