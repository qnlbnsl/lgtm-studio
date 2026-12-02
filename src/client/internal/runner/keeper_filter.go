package runner

import (
	"bytes"
	"strings"
	"sync"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keeperRedacted replaces a secret in the keeper's text, as the link's filter does.
const keeperRedacted = "[redacted]"

// keeperFilter masks every secret that a client gave the keeper. Text that the keeper takes while
// no client is attached is masked with that list. The client's link screens every report again
// when it numbers it.
type keeperFilter struct {
	mu      sync.Mutex
	secrets []string
	known   map[string]struct{}
}

// add adds secrets to the list. The list never forgets a value, as the link's filter never does,
// so a client can give it in several frames. An empty value is ignored.
func (f *keeperFilter) add(values [][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, value := range values {
		if len(value) == 0 {
			continue
		}
		if _, ok := f.known[string(value)]; ok {
			continue
		}
		if f.known == nil {
			f.known = make(map[string]struct{})
		}
		f.known[string(value)] = struct{}{}
		f.secrets = append(f.secrets, string(value))
	}
}

func (f *keeperFilter) outputFilter() OutputFilter {
	return OutputFilter{
		NewText: func() TextStream { return &keeperText{filter: f} },
		Display: func(text string, limit int) string {
			text = f.mask(text, true)
			if len(text) <= limit {
				return text
			}
			return strings.ToValidUTF8(text[:outputPrefix([]byte(text), limit)], "")
		},
		SafeKey: func(key string) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, secret := range f.secrets {
				if strings.Contains(key, secret) {
					return false
				}
			}
			return true
		},
	}
}

// mask replaces every secret in text. Without final, it keeps back a suffix that can still grow
// into a secret, and an incomplete character; maskPrefix returns that suffix.
func (f *keeperFilter) mask(text string, final bool) string {
	masked, _ := f.maskPrefix(text, final)
	return masked
}

func (f *keeperFilter) maskPrefix(text string, final bool) (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out strings.Builder
	pos := 0
	for pos < len(text) {
		tail := text[pos:]
		if !final && !utf8.FullRuneInString(tail) {
			break
		}
		size, partial := 0, false
		for _, secret := range f.secrets {
			switch {
			case len(secret) > len(tail):
				if !final && strings.HasPrefix(secret, tail) {
					partial = true
				}
			case len(secret) > size && strings.HasPrefix(tail, secret):
				size = len(secret)
			}
		}
		if partial {
			break
		}
		if size > 0 {
			out.WriteString(keeperRedacted)
			pos += size
			continue
		}
		character, width := utf8.DecodeRuneInString(tail)
		if character == utf8.RuneError && width == 1 || character == 0 {
			out.WriteRune(utf8.RuneError)
		} else {
			out.WriteString(tail[:width])
		}
		pos += width
	}
	return out.String(), text[pos:]
}

// keeperText masks the pieces of one text in order.
type keeperText struct {
	filter  *keeperFilter
	pending []byte
}

func (s *keeperText) Push(piece []byte) string {
	text, rest := s.filter.maskPrefix(string(append(s.pending, piece...)), false)
	s.pending = bytes.Clone([]byte(rest))
	return text
}

func (s *keeperText) Flush() string {
	text, _ := s.filter.maskPrefix(string(s.pending), true)
	s.pending = nil
	return text
}

// rescreenReport screens the text of an agent's output report again with the current secrets. It
// reports whether that masked anything; a report that it leaves the same stays refused.
func rescreenReport(event *linkv1.Event, secrets []string) bool {
	output := event.GetThreadOutput()
	masked := false
	if text := output.GetText(); text != nil {
		text.Text, masked = rescreenText(text.GetText(), secrets)
	}
	if piece := output.GetToolOutput(); piece != nil {
		var changed bool
		piece.Text, changed = rescreenText(piece.GetText(), secrets)
		masked = masked || changed
	}
	return masked
}

// rescreenText masks every secret in a complete text that a keeper screened with an older list.
// Each secret becomes a mark of its own length, so the text keeps its byte count: the positions of
// the item's later pieces stay right (issue 1867). It reports whether it masked anything.
func rescreenText(text string, secrets []string) (string, bool) {
	var out strings.Builder
	masked := false
	for pos := 0; pos < len(text); {
		size := 0
		for _, secret := range secrets {
			if len(secret) > size && strings.HasPrefix(text[pos:], secret) {
				size = len(secret)
			}
		}
		if size == 0 {
			_, width := utf8.DecodeRuneInString(text[pos:])
			out.WriteString(text[pos : pos+width])
			pos += width
			continue
		}
		masked = true
		out.WriteString(sameLengthMark(size))
		pos += size
	}
	return out.String(), masked
}

// sameLengthMark is the mark of a secret of size bytes: the keeper's mark, filled up with stars,
// or stars alone for a secret shorter than the mark.
func sameLengthMark(size int) string {
	if size < len(keeperRedacted) {
		return strings.Repeat("*", size)
	}
	return keeperRedacted + strings.Repeat("*", size-len(keeperRedacted))
}
