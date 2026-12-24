package gitenv

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"io"
	"net/url"
	"os/exec"
	"strings"
)

// MaxTokenBytes is the largest token that LendToken accepts, the limit of GetPushTokenResponse.
const MaxTokenBytes = 8192

// TokenUser is the user name that Git sends with a GitHub token, as GitHub documents for tokens of
// an App and of a person.
const TokenUser = "x-access-token"

var (
	errToken = errors.New("gitenv: the token is not a usable token")
	errHost  = errors.New("gitenv: the address is not a usable HTTPS or HTTP address")
)

// LendToken gives a token to a single Git command for one protocol and host.
// The helper receives it through a pipe. Git's own helpers cannot store or
// supply it. The caller must release the pipe after Git exits or fails to start.
func LendToken(cmd *exec.Cmd, address, token string) (release func(), err error) {
	if token == "" || len(token) > MaxTokenBytes ||
		strings.ContainsFunc(token, func(r rune) bool { return r < '!' || r > '~' }) {
		return nil, errToken
	}
	protocol, host, ok := tokenHost(address)
	if !ok {
		return nil, errHost
	}
	return lendToken(cmd, protocol, host, token)
}

// tokenHost returns the protocol and the host, with its port when the address names one, as Git
// sends them to a credential helper. Only HTTPS, and HTTP to the loopback stand-in of a test, can
// carry a token. The host holds only letters, digits, dots, hyphens, colons and brackets.
func tokenHost(address string) (string, string, bool) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.User != nil || parsed.Host == "" || parsed.Opaque != "" {
		return "", "", false
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		if host := parsed.Hostname(); host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return "", "", false
		}
	default:
		return "", "", false
	}
	for _, c := range parsed.Host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '-' || c == ':' || c == '[' || c == ']') {
			return "", "", false
		}
	}
	return parsed.Scheme, parsed.Host, true
}

// credentialQuestion binds a single well-formed Git request to its origin.
func credentialQuestion(input io.Reader) ([sha256.Size]byte, bool) {
	limit := &io.LimitedReader{R: input, N: 64 << 10}
	scan := bufio.NewScanner(limit)
	var protocol, host string
	for scan.Scan() {
		line := scan.Text()
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.ContainsAny(line, "\r\x00") {
			return [sha256.Size]byte{}, false
		}
		switch key {
		case "protocol":
			if protocol != "" || value == "" {
				return [sha256.Size]byte{}, false
			}
			protocol = value
		case "host":
			if host != "" || value == "" {
				return [sha256.Size]byte{}, false
			}
			host = value
		}
	}
	// Git may close the question at EOF instead of sending a blank line.
	return sha256.Sum256([]byte(protocol + "\x00" + host)), scan.Err() == nil && limit.N > 0 && protocol != "" && host != ""
}
