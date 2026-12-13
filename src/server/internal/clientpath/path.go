// Package clientpath checks client paths without interpreting them on the
// server's file system. Unix paths retain their slash semantics, including
// literal backslashes in file names. Windows clients report local drive paths.
package clientpath

import (
	"path"
	"strings"
	"unicode/utf8"
)

// Windows identifies a drive-qualified path in the spelling reported by a client.
func Windows(value string) bool {
	return len(value) >= 3 && value[1] == ':' && value[2] == '\\' &&
		('A' <= value[0] && value[0] <= 'Z' || 'a' <= value[0] && value[0] <= 'z')
}

// WindowsName excludes ambiguous trailing characters, device names (including
// their extensions), streams, separators, and parent components.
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

// Absolute preserves typed Unix paths for resolution by the client. Windows
// drive paths must be unambiguous, even before the client resolves them.
func Absolute(value string) bool {
	if !Windows(value) {
		return path.IsAbs(value)
	}
	if len(value) == 3 {
		return true
	}
	for part := range strings.SplitSeq(value[3:], "\\") {
		if !WindowsName(part) {
			return false
		}
	}
	return true
}

func CleanAbsolute(value string) bool {
	return Absolute(value) && (Windows(value) || path.Clean(value) == value)
}

// Base and Dir use the same separators as the client that reported the path.
func Base(value string) string {
	if !Windows(value) {
		return path.Base(value)
	}
	if len(value) == 3 {
		return "\\"
	}
	return value[strings.LastIndexByte(value, '\\')+1:]
}

func Dir(value string) string {
	if !Windows(value) {
		return path.Dir(value)
	}
	return value[:max(3, strings.LastIndexByte(value, '\\'))]
}
