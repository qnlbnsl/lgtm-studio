package runner

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
)

func TestAgentGitConfigDisablesAllSigning(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is unavailable.")
	}
	layout := newSandboxTestLayout(t)
	if err := writeSandboxGitConfig(t.Context(), layout.state, layout.home, filepath.Dir(git)); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"commit.gpgSign", "tag.gpgSign", "push.gpgSign"} {
		cmd := exec.Command(git, "config", "--file", sandbox.GitConfigFile(layout.state), "--type=bool", "--get", key)
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "false" {
			t.Errorf("The sandbox's %s returned %q, %v.", key, out, err)
		}
	}
}
