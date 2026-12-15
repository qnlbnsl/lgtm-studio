// Package browsercommand validates the closed set of shared tab actions.
package browsercommand

import (
	"net/url"
	"regexp"
	"strings"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A control reference comes from the last read in this grant. A CSS path
// could address another control after the page changes.
var browserSelector = regexp.MustCompile(`^ref:[0-9a-f]{32}$`)

func Valid(c *webv1.BrowserCommand) bool {
	if c == nil || (c.Focus != nil && c.Action != "open") || len(c.Selector) > 2048 || len(c.Text) > 8192 || len(c.Url) > 4096 || strings.ContainsRune(c.Text, 0) {
		return false
	}
	switch c.Action {
	case "read":
		return c.Selector == "" && c.Text == "" && c.Url == "" && c.Delta == 0
	case "click", "fill":
		return browserSelector.MatchString(c.Selector) && (c.Action == "fill" || c.Text == "") && c.Url == "" && c.Delta == 0
	case "scroll":
		return c.Selector == "" && c.Text == "" && c.Url == "" && c.Delta != 0 && c.Delta >= -10000 && c.Delta <= 10000
	case "navigate", "open":
		// Only the desktop can check the destination against the current tab's origin.
		u, err := url.Parse(c.Url)
		return err == nil && !strings.ContainsAny(c.Url, "\\\r\n") && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http") &&
			c.Selector == "" && c.Text == "" && c.Delta == 0
	}
	return false
}
