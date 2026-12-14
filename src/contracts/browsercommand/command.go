// Package browsercommand validates the closed set of shared tab actions.
package browsercommand

import (
	"net/url"
	"regexp"
	"strings"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

var browserSelector = regexp.MustCompile(`^body( > :nth-child\([1-9][0-9]{0,4}\)){1,32}$`)

func Valid(c *webv1.BrowserCommand) bool {
	if c == nil || len(c.Selector) > 2048 || len(c.Text) > 8192 || len(c.Url) > 4096 || strings.ContainsRune(c.Text, 0) {
		return false
	}
	switch c.Action {
	case "read":
		return c.Selector == "" && c.Text == "" && c.Url == "" && c.Delta == 0
	case "click", "fill":
		return browserSelector.MatchString(c.Selector) && (c.Action == "fill" || c.Text == "") && c.Url == "" && c.Delta == 0
	case "scroll":
		return c.Selector == "" && c.Text == "" && c.Url == "" && c.Delta != 0 && c.Delta >= -10000 && c.Delta <= 10000
	case "navigate":
		// Only the desktop can check the destination against the current tab's origin.
		u, err := url.Parse(c.Url)
		return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http") &&
			c.Selector == "" && c.Text == "" && c.Delta == 0
	}
	return false
}
