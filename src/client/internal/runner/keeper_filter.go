package runner

import (
	"bytes"
	"strings"
	"sync"
	"unicode/utf8"
)

// keeperRedacted replaces a secret in the keeper's text, as the link's filter does.
const keeperRedacted = "[redacted]"

// keeperFilter masks the secrets that the client gave the keeper last. Text that the keeper takes
// while no client is attached is masked with that list. The client's link screens every report
// again when it numbers it.
type keeperFilter struct {
	mu      sync.Mutex
	secrets []string
}

// set replaces the list of secrets. An empty value is ignored.
func (f *keeperFilter) set(values [][]byte) {
	secrets := make([]string, 0, len(values))
	for _, value := range values {
		if len(value) != 0 {
			secrets = append(secrets, string(value))
		}
	}
	f.mu.Lock()
	f.secrets = secrets
	f.mu.Unlock()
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
