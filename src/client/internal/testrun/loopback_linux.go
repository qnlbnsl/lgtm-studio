//go:build linux

package testrun

// loopbackScript brings up loopback in the new network namespace and then runs the command in
// place of the shell.
const loopbackScript = `ip link set lo up && exec "$@"`

// loopbackWrap runs argv in a new user and network namespace that holds only loopback (rule 12).
// Chromium drops its connections when containers add or remove network interfaces, and a
// namespace of its own holds none of them.
func loopbackWrap(argv []string) []string {
	return append([]string{"unshare", "--user", "--map-root-user", "--net", "sh", "-c", loopbackScript, "lgtm-loopback"}, argv...)
}

// loopbackTools names the programs that the namespace needs.
func loopbackTools() []string { return []string{"unshare", "ip"} }
