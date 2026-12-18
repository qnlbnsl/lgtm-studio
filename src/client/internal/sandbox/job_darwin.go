package sandbox

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
)

// Unlike an agent, a test may use localhost for its own services. Files outside
// the part and the system toolchain, including the shared temporary directory,
// stay hidden. Only the part and standard devices are writable.
func wrapJob(ctx context.Context, program, state string, writable, tools []string, socket string, loopback bool, argv []string) (Command, error) {
	var profile strings.Builder
	profile.WriteString(`(version 1)
(allow default)
(deny file-read*)
(deny file-write*)
(deny signal)
(allow signal (target same-sandbox))
(deny network-outbound (remote unix-socket (subpath "/")))
(allow network-outbound (remote unix-socket (literal "/private/var/run/mDNSResponder")))
(allow file-read* (literal "/") (literal "/var") (literal "/etc") (literal "/tmp") (subpath "/private/var/select")
 (literal "/Library/Preferences/com.apple.dt.Xcode.plist") (literal "/opt") (literal "/Applications") (literal "/Library") (subpath "/Library/Apple")
 (subpath "/System") (subpath "/usr") (subpath "/bin") (subpath "/sbin")
 (subpath "/dev") (subpath "/private/etc") (subpath "/private/var/db/dyld")
 (subpath "/Library/Developer") (subpath "/Applications/Xcode.app")
 (subpath "/opt/homebrew") (subpath "/opt/local") (subpath "/nix/store"))
(allow file-write* (literal "/dev/null") (literal "/dev/zero") (literal "/dev/random")
 (literal "/dev/urandom") (literal "/dev/dtracehelper") (literal "/dev/ptmx") (regex #"^/dev/ttys[0-9]+$") (subpath "/dev/fd"))
(deny mach-lookup (global-name "com.apple.securityd.xpc") (global-name "com.apple.securityd")
 (global-name "com.apple.secd") (global-name "com.apple.security.keychaind")
 (global-name "com.apple.security.agent") (global-name "com.apple.security.agent.login")
 (global-name "com.apple.security.authhost") (global-name "com.apple.authd"))
`)
	w := &profileWriter{}
	if loopback {
		w.line(`(deny network-outbound (remote ip "*:*"))`)
		w.line(`(allow network-outbound (remote ip "localhost:*"))`)
	}
	w.rule("deny", "file-read*", "subpath", state)
	paths := slices.Concat(tools, []string{socket}, writable)
	for _, path := range paths {
		if path == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return Command{}, err
		}
		write := slices.Contains(writable, path)
		w.show(real, write)
		if write || path == socket {
			literal, err := sbplString(real)
			if err != nil {
				return Command{}, err
			}
			w.line("(allow network-outbound (remote unix-socket (subpath " + literal + ")))")
		}
		for dir := filepath.Dir(real); ; dir = filepath.Dir(dir) {
			w.rule("allow", "file-read-metadata", "literal", dir)
			if dir == "/" {
				break
			}
		}
	}
	var mounts []Row
	for _, path := range slices.Concat(tools, writable) {
		mounts = append(mounts, Row{Target: path})
	}
	if err := new(Plan).protectEnvironment(ctx, state, mounts); err != nil {
		return Command{}, err
	}
	w.line(denyEnvironmentFiles)
	if w.err != nil {
		return Command{}, w.err
	}
	profile.WriteString(strings.Join(w.lines, "\n"))
	args := append([]string{program, "-p", profile.String()}, argv...)
	return Command{Path: program, Args: args}, nil
}
