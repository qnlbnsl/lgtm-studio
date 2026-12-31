//go:build !darwin && !windows

package previews

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// processStart reads the start time in clock ticks on Linux. It returns zero if the start time
// could not be read or the system has no /proc.
func processStart(pid int) uint64 {
	_, start := processIdentity(pid)
	return start
}

func processIdentity(pid int) (parent int, start uint64) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, 0
	}
	// The command name in parentheses may hold spaces, so the fields count from its end.
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return 0, 0
	}
	fields := strings.Fields(text[end+1:])
	// The start time is field 22 of the line, the 20th after the command name.
	if len(fields) < 20 {
		return 0, 0
	}
	parent, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0
	}
	start, err = strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, 0
	}
	return parent, start
}
