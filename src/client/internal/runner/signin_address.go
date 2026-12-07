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
	address := takeSignInHyperlink(&s.pending, text, func(address string) bool {
		parsed, err := url.Parse(address)
		return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
	})
	s.found = address != ""
	return address
}

// takeSignInHyperlink reads an Operating System Command 8 target across terminal reads.
func takeSignInHyperlink(pending *string, text string, accept func(string) bool) string {
	const start = "\x1b]8;"
	buffer := *pending + text
	*pending = ""
	for {
		i := strings.Index(buffer, start)
		if i < 0 {
			for n := min(len(start)-1, len(buffer)); n > 0; n-- {
				if strings.HasSuffix(buffer, start[:n]) {
					*pending = start[:n]
					break
				}
			}
			return ""
		}
		buffer = buffer[i+len(start):]
		end := strings.IndexAny(buffer, "\a\x1b")
		if end < 0 || end == len(buffer)-1 && buffer[end] == '\x1b' {
			if len(buffer) <= signInAddressLimit+256 {
				*pending = start + buffer
			}
			return ""
		}
		value := buffer[:end]
		switch {
		case buffer[end] == '\a':
			buffer = buffer[end+1:]
		case buffer[end+1] == '\\':
			buffer = buffer[end+2:]
		default:
			buffer = buffer[end:]
			continue
		}
		_, address, ok := strings.Cut(value, ";")
		if ok && len(address) <= signInAddressLimit && accept(address) {
			return address
		}
	}
}
