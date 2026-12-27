// Package localmodel validates the owner-selected OpenAI-compatible base URL.
package localmodel

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
)

var basePath = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)*/?$`)

var hostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*\.?$`)
var shared = netip.PrefixFrom(netip.AddrFrom4([4]byte{100, 64}), 10)

func Private(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Zone() == "" && (ip.IsLoopback() || ip.IsPrivate() || shared.Contains(ip))
}

// ValidURL checks syntax and numeric addresses. Names must be resolved
// and checked on the runner at dial time, including on reconnect.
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
	if err == nil {
		return Private(ip)
	}
	return len(u.Hostname()) <= 253 && hostname.MatchString(u.Hostname())
}
