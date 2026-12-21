package folders

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/signing"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestMergeSignsWithTheMachinesKey checks the decision of 2026-12-07: a merge whose identity asks for
// signing is signed with the machine's key through the environment, and the checkout's own settings
// do not change.
func TestMergeSignsWithTheMachinesKey(t *testing.T) {
	// Serial. This case changes the process environment.
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed.")
	}
	f, root, first := mergeCheckout(t)
	workspace := filepath.Join(f.base, "workspace")
	makeCheckoutDir(t, workspace)
	state := filepath.Join(f.base, "state")
	makeCheckoutDir(t, state)
	public, refusal := signing.MakeKey(t.Context(), state)
	if refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED {
		t.Fatal(refusal)
	}
	command := mergeCommand(root, first, "main", "work")
	command.Identity = &linkv1.GitIdentity{Name: "Octo Cat", Email: "octo@example.com", Sign: true}
	result, err := MergeBranch(t.Context(), command, MergeOptions{Workspace: workspace, SafeKey: safeEverything,
		SigningKey: signing.ReadyKey(state)})
	if err != nil || result.Done == nil {
		t.Fatalf("merge = %v, %v; want a merge", result, err)
	}
	allowed := filepath.Join(f.base, "allowed_signers")
	if err := os.WriteFile(allowed, []byte("octo@example.com "+public+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	shown := f.gitCommand(t, root, "-c", "gpg.ssh.allowedSignersFile="+allowed, "log", "-1", "--format=%G? %an <%ae>", "main")
	if shown != "G Octo Cat <octo@example.com>" {
		t.Fatalf("the merge commit shows %q; want a good signature of the identity", shown)
	}
	if config, err := os.ReadFile(filepath.Join(root, ".git", "config")); err != nil || strings.Contains(string(config), "signing") {
		t.Fatalf("the merge changed the checkout's settings: %q, %v", config, err)
	}
}
