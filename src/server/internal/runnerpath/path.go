// Package runnerpath checks runner paths without interpreting them on the
// server's file system. Unix paths retain their slash semantics, including
// literal backslashes in file names. Windows runners report local drive paths.
package runnerpath

import (
	"path"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// Windows identifies a drive-qualified path in the spelling reported by a runner.
func Windows(value string) bool {
	return len(value) >= 3 && value[1] == ':' && value[2] == '\\' &&
		('A' <= value[0] && value[0] <= 'Z' || 'a' <= value[0] && value[0] <= 'z')
}

// WindowsName checks one path component using the Windows runner's rules.
func WindowsName(name string) bool { return platform.WindowsName(name) }

// Absolute preserves typed Unix paths for resolution by the runner. Windows
// drive paths must be unambiguous, even before the runner resolves them.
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

// Base and Dir use the same separators as the runner that reported the path.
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
