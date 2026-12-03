package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxServerBytes = 512
	maxTokenBytes  = 512
	maxReasonBytes = 512
	// maxReplyBytes is how much of ntfy's answer is read for its reason.
	maxReplyBytes = 4096
)

// topicPattern is a topic of ntfy: 1 to 64 letters, digits, underscores or dashes.
var topicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// cleanServer accepts an https address of at most 512 bytes with a host and no user, query or
// fragment, or an http address on loopback for a stand-in on the same machine. It returns the
// address without a trailing slash.
func cleanServer(address string) (string, bool) {
	if address == "" || len(address) > maxServerBytes || strings.ContainsAny(address, "?#\\") ||
		strings.ContainsFunc(address, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", false
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" ||
		strings.HasSuffix(parsed.Host, ":") {
		return "", false
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		ip := net.ParseIP(parsed.Hostname())
		if parsed.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", false
		}
	default:
		return "", false
	}
	return parsed.Scheme + "://" + strings.ToLower(parsed.Host) + strings.TrimRight(parsed.EscapedPath(), "/"), true
}

// validToken is a token of at most 512 printable characters without spaces, which a header can
// carry.
func validToken(token string) bool {
	if token == "" || len(token) > maxTokenBytes {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] <= ' ' || token[i] >= 0x7f {
			return false
		}
	}
	return true
}

// message is what one post to ntfy carries.
type message struct {
	Title    string
	Text     string
	Link     string
	Priority int
}

// ntfyPost is ntfy's message as JSON, posted to the server's root.
type ntfyPost struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Click    string `json:"click,omitempty"`
	Priority int    `json:"priority,omitempty"`
}

// carrier sends to one ntfy server and topic, with the token when one is set.
type carrier struct {
	server, topic, token string
}

// send posts one message and returns whether ntfy took it, with the reason when it did not. The
// reason never holds the token. The attempt ends after limit.
func (c carrier) send(ctx context.Context, client *http.Client, limit time.Duration, m message) (bool, string) {
	body, err := json.Marshal(ntfyPost{Topic: c.topic, Title: m.Title, Message: m.Text, Click: m.Link, Priority: m.Priority})
	if err != nil {
		return false, "The message could not be written."
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.server+"/", bytes.NewReader(body))
	if err != nil {
		return false, "The ntfy server address is not valid."
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return false, "ntfy did not answer in time."
		}
		return false, "ntfy could not be reached."
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, ""
	}
	return false, refusal(resp.StatusCode, reply)
}

// refusal names ntfy's status and the error that its answer gives, cut to 512 bytes.
func refusal(status int, reply []byte) string {
	var answer struct {
		Error string `json:"error"`
	}
	detail := ""
	if json.Unmarshal(reply, &answer) == nil {
		detail = answer.Error
	} else if line, _, _ := strings.Cut(string(reply), "\n"); utf8.ValidString(line) {
		detail = line
	}
	detail = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, detail))
	reason := fmt.Sprintf("ntfy answered %d.", status)
	if detail != "" {
		reason = fmt.Sprintf("ntfy answered %d: %s", status, detail)
	}
	return cutText(reason, maxReasonBytes)
}

// cutText cuts a text to at most limit bytes at a whole character.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// newHTTPClient follows no redirect, so that the token never travels to another address.
func newHTTPClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
