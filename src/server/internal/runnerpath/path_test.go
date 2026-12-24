package runnerpath

import (
	"strings"
	"testing"
)

func TestRunnerPaths(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ path, dir, base string }{
		{"/", "/", "/"},
		{"/workspace/back\\slash", "/workspace", "back\\slash"},
		{"/nul./CON", "/nul.", "CON"},
		{"C:\\", "C:\\", "\\"},
		{"C:\\Code", "C:\\", "Code"},
		{"d:\\My code\\é", "d:\\My code", "é"},
	} {
		if !Absolute(tt.path) || !CleanAbsolute(tt.path) || Dir(tt.path) != tt.dir || Base(tt.path) != tt.base {
			t.Errorf("wrong interpretation of %q", tt.path)
		}
	}
	for _, invalid := range []string{
		"C:relative", "C:/not-native", "C:\\one/two", "\\\\host\\share", "\\\\?\\C:\\name", "\\\\.\\pipe\\name",
		"C:\\..\\escape", "D:\\.\\escape", "C:\\nested\\", "C:\\\\name", "C:\\file:stream", "C:\\CON.txt",
		"C:\\LPT².ext", "C:\\aux .log", "C:\\trailing.", "C:\\trailing ", "C:\\a*b", "C:\\x\ny",
		"C:\\" + strings.Repeat("a", 256), "7:\\name",
	} {
		if Absolute(invalid) || CleanAbsolute(invalid) {
			t.Errorf("accepted %q", invalid)
		}
	}
	if !Absolute("/workspace/a/../b") || CleanAbsolute("/workspace/a/../b") {
		t.Error("changed typed Unix semantics")
	}
}
