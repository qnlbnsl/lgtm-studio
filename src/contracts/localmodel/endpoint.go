// Package localmodel validates the owner-selected OpenAI-compatible base URL.
package localmodel

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
)

var basePath = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)*/?$`)

// ValidURL requires a literal address so the target cannot change after validation.
func ValidURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !basePath.MatchString(u.EscapedPath()) {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && ip.Zone() == "" && (ip.IsLoopback() || ip.IsPrivate())
}
