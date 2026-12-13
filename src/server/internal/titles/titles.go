// Package titles suggests short, local display names for new projects and chats.
package titles

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	paragraph = regexp.MustCompile(`\r?\n[\t ]*\r?\n`)
	leadIn    = regexp.MustCompile(`(?i)^((hi|hello|hey)[,!.] +)?` +
		`((please|help me|help us|let['’]s|(can|could|would) (you|we)|` +
		`(the|our|my) goal is to|be able to|` +
		`(as an? [^,.!?]{1,48}, )?(i|we)( would like|['’]d like| want| need)( you)? to)[ ,]+)*`)
)

// FromText suggests a title only when the owner has not supplied one. The
// caller keeps the original goal or message separately. Blank input returns "".
func FromText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if at := paragraph.FindStringIndex(text); at != nil {
		text = text[:at[0]]
	}
	text = strings.Join(strings.Fields(text), " ")
	subject := text
	if prefix := leadIn.FindString(text); prefix != "" && prefix != text {
		subject = text[len(prefix):]
		first, size := utf8.DecodeRuneInString(subject)
		subject = string(unicode.ToUpper(first)) + subject[size:]
	}
	// A period inside a filename, version or identifier is part of the subject.
	for i, r := range subject {
		if strings.ContainsRune("!?。！？؟।；;，", r) ||
			(r == '.' || r == ',') && (i+1 == len(subject) || subject[i+1] == ' ') {
			if i > 0 {
				subject = strings.TrimSpace(subject[:i])
			}
			break
		}
	}
	return shortPhrase(subject)
}

const (
	maxWords    = 7
	maxRunes    = 42
	maxBytes    = 128
	maxUnbroken = 24
)

// Keep complete words when possible. For text without spaces, leave room
// for the title in the sidebar even when each character is double width.
func shortPhrase(subject string) string {
	words := strings.Fields(subject)
	end, size, runes := 0, 0, 0
	for i, word := range words[:min(len(words), maxWords)] {
		n := utf8.RuneCountInString(word)
		// Keep the subject even when a short verb precedes a long token.
		clipped := i < 2 && n > maxUnbroken
		if clipped {
			word = string([]rune(word)[:maxUnbroken])
			words[i] = word
			n = maxUnbroken
		}
		if size+len(word) > maxBytes || runes+n > maxRunes {
			break
		}
		size += len(word) + 1
		runes += n + 1
		end++
		if clipped {
			break
		}
	}
	if end == len(words) {
		return strings.Join(words, " ")
	}

	// Prefer the end of the main clause to a fragment of the next one.
	// Include the first omitted word when looking for a natural break.
findBreak:
	for i := end; i >= 3; i-- {
		switch strings.ToLower(words[i]) {
		case "and", "but", "so", "because", "before", "after", "with", "for", "into", "from", "to",
			"using", "without", "through", "while", "when", "then", "—", "-":
			end = i
			break findBreak
		}
	}
	for end > 1 {
		switch strings.ToLower(words[end-1]) {
		case "a", "an", "the", "and", "or", "to", "for", "of", "in", "on", "with", "that", "as", "by", "at", "from", "into":
			end--
		default:
			return strings.Join(words[:end], " ")
		}
	}
	return words[0]
}
