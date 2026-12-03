//go:build !linux

package testrun

// loopbackWrap changes nothing outside Linux: the setting network loopback has no effect on macOS
// (rule 12).
func loopbackWrap(argv []string) []string { return argv }

// loopbackTools names no program outside Linux.
func loopbackTools() []string { return nil }
