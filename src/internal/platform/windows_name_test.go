package platform

import (
	"strings"
	"testing"
)

func TestWindowsName(t *testing.T) {
	t.Parallel()
	// A non-BMP character uses two units of the Windows name limit.
	pairs := strings.Repeat("🙂", 127)
	for _, name := range []string{"entry", "My Docs", ".github", "é.txt", "auxiliary", "COM10", pairs + "x"} {
		if !WindowsName(name) || WindowsGitName(name) {
			t.Errorf("refused %q", name)
		}
	}
	for _, name := range []string{"", ".", "..", "name.", "name ", "dir/file", `dir\file`, "file:stream",
		"CON.txt", "lPt².log", "COM1 .txt", "AUX", "control\x01", "invalid\xff", pairs + "xx"} {
		if WindowsName(name) {
			t.Errorf("accepted %q", name)
		}
	}
	for _, name := range []string{".git", ".GiT", "git~1", "GIT~1"} {
		if !WindowsGitName(name) {
			t.Errorf("missed Git directory %q", name)
		}
	}
}
