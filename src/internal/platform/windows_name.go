package platform

import (
	"strings"
	"unicode/utf8"
)

// WindowsName excludes ambiguous trailing characters, device names (including
// their extensions), streams, separators, and parent components. The server
// applies these rules even when its own filesystem uses Unix paths.
func WindowsName(name string) bool {
	if name == "" || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") ||
		strings.ContainsAny(name, "/\\:*?\"<>|") || !utf8.ValidString(name) {
		return false
	}
	units := 0
	for _, r := range name {
		if r < 32 {
			return false
		}
		units++
		if r > 0xffff {
			units++
		}
	}
	if units > 255 {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "NUL", "PRN", "AUX", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		suffix := base[3:]
		if utf8.RuneCountInString(suffix) == 1 && strings.Contains("123456789¹²³", suffix) {
			return false
		}
	}
	return true
}

// WindowsGitName includes the short name of the Git metadata directory.
func WindowsGitName(name string) bool {
	return strings.EqualFold(name, ".git") || strings.EqualFold(name, "git~1")
}
