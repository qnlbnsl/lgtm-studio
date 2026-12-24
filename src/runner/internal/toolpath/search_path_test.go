package toolpath

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAgentSearchPathFallsBackToSystemFolders checks issue 1841: a service whose search path holds
// no trusted folder gives its agents the trusted system folders, never an empty search path.
func TestAgentSearchPathFallsBackToSystemFolders(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	open := filepath.Join(root, "open")
	if err := os.Mkdir(open, 0o755); err != nil || os.Chmod(open, 0o777) != nil {
		t.Fatal("create a folder that other accounts can write")
	}
	policy := servicePolicy("linux", root, accountBook{})
	system := func() []string { return []string{"/usr/bin", "/bin"} }
	if got := agentSearchPath(open+string(os.PathListSeparator)+"relative", policy, system); got != "/usr/bin:/bin" {
		t.Errorf("an untrusted search path gave the agents %q, want the system folders", got)
	}
	if got := agentSearchPath("/usr/bin", policy, func() []string { return []string{"/sbin"} }); got != "/usr/bin" {
		t.Errorf("a trusted search path gave the agents %q, want it unchanged", got)
	}
}
