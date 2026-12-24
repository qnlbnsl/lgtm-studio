// Package linuxworker defines the narrow launch interface between the
// Windows runner and a separately enrolled, dedicated Linux runner.
package linuxworker

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
)

const (
	Role         = "linux-worker"
	GuestRole    = "linux-worker-guest"
	distribution = "LGTM-Studio"
	account      = "lgtm"
	home         = "/var/lib/lgtm-worker"
	client       = "/usr/local/bin/lgtm-runner"
	search       = "/usr/local/bin:/usr/bin:/bin"
)

var errUsage = errors.New("use linux-worker status, setup <image> <folder>, upgrade, check [local-server], join <server> -, run or end-agents")

func validArgs(args []string) bool {
	if len(args) == 1 {
		return args[0] == "run" || args[0] == "status" || args[0] == "check" || args[0] == "end-agents"
	}
	if len(args) == 2 && args[0] == "check" {
		u, err := url.Parse(args[1])
		if err != nil || u.Scheme != "http" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return false
		}
		ip, err := netip.ParseAddr(u.Hostname())
		return err == nil && ip.IsLoopback()
	}
	if len(args) != 3 || args[0] != "join" || args[2] != "-" {
		return false
	}
	u, err := url.Parse(args[1])
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil &&
		(u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(args[1], "\r\n\x00")
}

// No inherited Windows PATH, user profile, shell, environment, or enrollment
// secret crosses in the arguments. WSL launches only the installed guest.
func command(version string, args []string, stopOnEOF bool) ([]string, error) {
	if !validArgs(args) {
		return nil, errUsage
	}
	argv := guestAccount()
	if stopOnEOF && args[0] == "run" {
		argv = append(argv, "LGTM_STOP_ON_STDIN_EOF=true")
	}
	argv = append(argv, client, GuestRole, version)
	return append(argv, args...), nil
}

func guestAccount() []string {
	return []string{"--distribution", distribution, "--user", account, "--cd", "/", "--exec", "/usr/bin/env", "-i",
		"HOME=" + home, "USER=" + account, "LOGNAME=" + account, "PATH=" + search, "LANG=C.UTF-8"}
}
