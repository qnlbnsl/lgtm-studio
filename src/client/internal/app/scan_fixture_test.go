package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/harness"
)

// privateScanRoot gives the stand-ins a private directory outside the shared
// temporary directories, where an unrelated .git entry can prevent a probe.
func privateScanRoot(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		t.Fatal("the harness scan fixture needs an absolute account home")
	}
	base, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatalf("resolve the account home for the harness scan fixture: %v", err)
	}
	for _, shared := range []string{os.TempDir(), "/tmp", "/var/tmp"} {
		shared, err := filepath.EvalSymlinks(shared)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("resolve the shared temporary directory: %v", err)
		}
		if relative, err := filepath.Rel(shared, base); err == nil && filepath.IsLocal(relative) {
			t.Fatal("the harness scan fixture needs an account home outside the shared temporary directory")
		}
	}
	if harness.AgentSearchPath(base, "") != base {
		t.Fatal("the harness scan distrusts the account home or one of its ancestors")
	}
	root, err := os.MkdirTemp(base, ".lgtm-scan-test-")
	if err != nil {
		t.Fatalf("create the private harness scan fixture: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove the private harness scan fixture: %v", err)
		}
	})
	return root
}
