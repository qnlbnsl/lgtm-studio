package runner

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	antigravityRowEnd       = regexp.MustCompile("\r\n?|\n|\x1b\\[[0-9]*[BE]")
	antigravityDecoration   = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\a\x1b]*(?:\a|\x1b\\\\)")
	antigravityAddressToken = regexp.MustCompile("^[^[:space:]<>\"'\x00-\x1f\x7f]+")
)

// antigravitySignInAddress prefers the terminal hyperlink target. For printed addresses,
// it keeps the candidate across line breaks until the program draws the next prompt.
type antigravitySignInAddress struct {
	hyperlink string
	row       string
	candidate string
	uncertain bool
	skipRow   bool
}

func (s *antigravitySignInAddress) push(text string) string {
	if address := takeSignInHyperlink(&s.hyperlink, text, completeAntigravityAddress); address != "" {
		return address
	}
	rows := s.row + text
	for {
		end := antigravityRowEnd.FindStringIndex(rows)
		if end == nil || end[1] == len(rows) && rows[end[0]] == '\r' && end[1]-end[0] == 1 {
			break
		}
		if address := s.readRow(rows[:end[0]], true); address != "" {
			return address
		}
		s.skipRow = false
		rows = rows[end[1]:]
	}
	if len(rows) > signInAddressLimit || s.skipRow {
		s.row, s.candidate, s.skipRow = "", "", true
		return ""
	}
	s.row = strings.Clone(rows)
	return s.readRow(strings.TrimSuffix(s.row, "\r"), false)
}

func (s *antigravitySignInAddress) readRow(raw string, ended bool) string {
	if s.skipRow || len(raw) > signInAddressLimit {
		s.candidate = ""
		return ""
	}
	row := strings.TrimLeft(antigravityDecoration.ReplaceAllString(raw, ""), " \t")
	if row == "" {
		return ""
	}
	if s.candidate != "" {
		token := antigravityAddressToken.FindString(row)
		singleToken := token == strings.TrimRight(row, " \t")
		switch {
		case !strings.HasPrefix(token, "https://") && strings.ContainsAny(token, "&="):
			return s.takeToken(s.candidate, row, token, ended, false)
		case !ended && (singleToken && (token == row || !strings.HasSuffix(token, ":")) || row[0] == '\x1b'):
			// A read can end partway through a continuation or an escape sequence.
			return ""
		case singleToken && !strings.HasPrefix(token, "https://") && !strings.HasSuffix(token, ":"):
			// A subsequent query parameter can confirm that a lone word was part of a wrap.
			return s.takeToken(s.candidate, row, token, ended, true)
		default:
			address := s.candidate
			s.candidate = ""
			if !s.uncertain && completeAntigravityAddress(address) {
				return address
			}
		}
	}
	if start := strings.Index(row, "https://"); start >= 0 {
		row = row[start:]
		return s.takeToken("", row, antigravityAddressToken.FindString(row), ended, false)
	}
	return ""
}

func (s *antigravitySignInAddress) takeToken(prefix, row, token string, ended, uncertain bool) string {
	if strings.TrimSpace(row[len(token):]) == "" {
		if ended {
			s.candidate = prefix + token
			s.uncertain = uncertain
			if len(s.candidate) > signInAddressLimit {
				s.candidate = ""
			}
		}
		return ""
	}
	if row[len(token)] == '\x1b' && !ended {
		return ""
	}
	address := prefix + token
	if row[len(token)] != '\x1b' && completeAntigravityAddress(address) {
		return address
	}
	s.candidate = ""
	return ""
}

func completeAntigravityAddress(address string) bool {
	if len(address) > signInAddressLimit || strings.HasSuffix(address, "&") ||
		antigravityAuthorizationLink([]byte(address)) != address {
		return false
	}
	_, query, ok := strings.Cut(address, "?")
	if !ok {
		return false
	}
	params, err := url.ParseQuery(query)
	return err == nil && params.Get("client_id") != "" && params.Get("redirect_uri") != "" && params.Get("scope") != ""
}
