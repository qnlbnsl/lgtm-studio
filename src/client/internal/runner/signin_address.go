package runner

import (
	"net/url"
	"strings"
)

const signInAddressLimit = 8192

// claudeSignInAddress reads the target of the first web hyperlink in the masked output of
// setup-token. The program sends the whole target in an OSC 8 sequence before drawing its
// label. The label can wrap or be redrawn without changing the target.
type claudeSignInAddress struct {
	pending string
	found   bool
}

func (s *claudeSignInAddress) push(text string) string {
	if s.found {
		return ""
	}
	const start = "\x1b]8;"
	s.pending += text
	for {
		i := strings.Index(s.pending, start)
		if i < 0 {
			for n := min(len(start)-1, len(s.pending)); n > 0; n-- {
				if strings.HasSuffix(s.pending, start[:n]) {
					s.pending = strings.Clone(s.pending[len(s.pending)-n:])
					return ""
				}
			}
			s.pending = ""
			return ""
		}
		s.pending = s.pending[i+len(start):]
		end := strings.IndexAny(s.pending, "\a\x1b")
		if end < 0 || end == len(s.pending)-1 && s.pending[end] == '\x1b' {
			if len(s.pending) <= signInAddressLimit+256 {
				s.pending = start + s.pending
			} else {
				s.pending = ""
			}
			return ""
		}
		value := s.pending[:end]
		switch {
		case s.pending[end] == '\a':
			s.pending = s.pending[end+1:]
		case s.pending[end+1] == '\\':
			s.pending = s.pending[end+2:]
		default:
			s.pending = s.pending[end:]
			continue
		}
		_, address, ok := strings.Cut(value, ";")
		if ok && len(address) <= signInAddressLimit {
			if parsed, err := url.Parse(address); err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil {
				s.pending, s.found = "", true
				return address
			}
		}
	}
}
