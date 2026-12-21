package terminal

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestWindowsShellUsesConsole(t *testing.T) {
	t.Parallel()
	manager := NewManager(Options{StateDir: t.TempDir(), ClientWait: time.Minute, Env: []string{
		"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + t.TempDir(), "Path=" + os.Getenv("SystemRoot") + `\System32`,
		"LgTm_client_secret=must-stay-private", "PROMPT=ready$G",
	}})
	closeAll(t, manager, "windows")
	a, err := manager.Open(t.Context(), "windows", t.TempDir(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	output := read(a)
	output.until(t, "ready>")
	if err := manager.Resize(t.Context(), "windows", 100, 30); err != nil {
		t.Fatal(err)
	}
	if err := a.Write([]byte("echo [%TERM%][%LGTM_CLIENT_SECRET%]\r")); err != nil {
		t.Fatal(err)
	}
	text := output.until(t, "[xterm-256color]")
	if strings.Contains(text, "must-stay-private") {
		t.Fatal("secret reached the shell")
	}
	if err := a.Write([]byte("exit 7\r")); err != nil {
		t.Fatal(err)
	}
	if code := output.exit(t); code != 7 {
		t.Fatalf("shell exit %d", code)
	}
}
