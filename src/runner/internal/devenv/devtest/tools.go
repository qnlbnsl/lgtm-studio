// Package devtest provides synthetic tool installations for runner tests.
package devtest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolpath"
)

// ToolDir creates a private directory for tools outside any checkout.
// A sandbox can temporarily place a .git entry in /tmp, so prefer an
// explicit temporary directory or /var/tmp before trying /tmp.
func ToolDir(t *testing.T) string {
	t.Helper()
	trusted := toolpath.ToolCheck("")
	for _, parent := range []string{os.Getenv("TMPDIR"), "/var/tmp", "/tmp"} {
		if !trusted(parent) {
			continue
		}
		base, err := filepath.EvalSymlinks(parent)
		if err != nil {
			continue
		}
		dir, err := os.MkdirTemp(base, "lgtm-devtest-")
		if err != nil {
			continue
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(dir); err != nil {
				t.Error(err)
			}
		})
		return dir
	}
	t.Fatal("cannot create a trusted tool directory outside a checkout; set TMPDIR to a trusted directory")
	return ""
}
